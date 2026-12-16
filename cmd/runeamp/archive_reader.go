package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"os/exec"
	"path"
	"strconv"
	"strings"
)

type archiveLimits struct {
	upload, expanded int64
	entries, depth   int
}

func archiveNumber(key string, def, min, max int64) int64 {
	n, e := strconv.ParseInt(env(key, ""), 10, 64)
	if e != nil || n < min || n > max {
		return def
	}
	return n
}
func importLimits() archiveLimits {
	return archiveLimits{
		archiveNumber("RUNEAMP_ARCHIVE_UPLOAD_MIB", 2048, 1, 32768) << 20,
		archiveNumber("RUNEAMP_ARCHIVE_EXPANDED_MIB", 8192, 1, 131072) << 20,
		int(archiveNumber("RUNEAMP_ARCHIVE_ENTRIES", 500000, 1, 2000000)),
		int(archiveNumber("RUNEAMP_ARCHIVE_DEPTH", 12, 0, 32)),
	}
}
func archiveSuffix(name string) string {
	for _, s := range []string{".tar.gz", ".tar.bz2", ".tar.xz", ".tar.zst", ".tgz", ".tbz2", ".tbz", ".txz", ".tzst", ".zip", ".7z", ".rar", ".tar", ".gz", ".bz2", ".xz", ".zst"} {
		if strings.HasSuffix(strings.ToLower(name), s) {
			return s
		}
	}
	return ""
}
func rawSuffix(s string) bool { return s == ".gz" || s == ".bz2" || s == ".xz" || s == ".zst" }
func spaceCheck(f *os.File, n int64) error {
	var st unix.Statfs_t
	if e := unix.Fstatfs(int(f.Fd()), &st); e != nil {
		return e
	}
	if n < 0 || uint64(n) > uint64(st.Bavail)*uint64(st.Bsize) {
		return errors.New("Недостаточно свободного места")
	}
	return nil
}

type spaceWriter struct {
	f       *os.File
	checked int64
}

func (w *spaceWriter) Write(b []byte) (int, error) {
	if w.checked <= 0 {
		if e := spaceCheck(w.f, int64(len(b))); e != nil {
			return 0, e
		}
		w.checked = 1 << 20
	}
	n, e := w.f.Write(b)
	w.checked -= int64(n)
	return n, e
}

type frameReader struct {
	r    io.Reader
	left uint32
	done bool
}

func (r *frameReader) Read(b []byte) (int, error) {
	if r.done {
		return 0, io.EOF
	}
	if r.left == 0 {
		if e := binary.Read(r.r, binary.LittleEndian, &r.left); e != nil {
			return 0, e
		}
		if r.left == 0 {
			r.done = true
			return 0, io.EOF
		}
		if r.left > 65536 {
			return 0, errors.New("Некорректный блок архива")
		}
	}
	n, e := io.ReadFull(r.r, b[:min(len(b), int(r.left))])
	r.left -= uint32(n)
	return n, e
}
func (z *zipImport) consume(src io.Reader, dst io.Writer, size, limit int64) (int64, error) {
	if size >= 0 && (size > limit || size > z.budget) {
		return 0, errors.New("Превышен лимит распаковки архива")
	}
	allowed := min(limit, z.budget)
	if size >= 0 {
		allowed = min(allowed, size)
	}
	n, e := io.Copy(dst, io.LimitReader(contextReader{z.ctx, src}, allowed+1))
	z.budget -= n
	if n > allowed {
		return n, errors.New("Превышен лимит распаковки архива")
	}
	if e != nil {
		return n, e
	}
	if size >= 0 && n != size {
		return n, damaged(errors.New("Неверный размер записи"))
	}
	return n, nil
}

// For solid archives even skipped entries must be consumed under the global
// expanded-byte budget. Only our Go code creates files, through os.Root.
func (z *zipImport) readArchive(f *os.File, name, prefix string, depth int) error {
	ctx, cancel := context.WithCancel(z.ctx)
	defer cancel()
	mode := "archive"
	suffix := archiveSuffix(name)
	if rawSuffix(suffix) {
		mode = "raw"
	}
	cmd := exec.CommandContext(ctx, "runeamp-archive-reader", mode)
	cmd.ExtraFiles = []*os.File{f}
	if _, e := f.Seek(0, 0); e != nil {
		return e
	}
	out, e := cmd.StdoutPipe()
	if e != nil {
		return e
	}
	if e = cmd.Start(); e != nil {
		return e
	}
	defer func() { cancel(); _ = cmd.Wait() }()
	r := bufio.NewReaderSize(out, 65536)
	z.report.Archives++
	for {
		var length uint32
		if e = binary.Read(r, binary.LittleEndian, &length); e != nil {
			if z.ctx.Err() != nil {
				return z.ctx.Err()
			}
			return damaged(e)
		}
		if length == 0 {
			if e = cmd.Wait(); e != nil {
				return damaged(e)
			}
			return nil
		}
		if length > 65536 {
			return damaged(errors.New("Слишком длинное имя записи"))
		}
		b := make([]byte, length)
		if _, e = io.ReadFull(r, b); e != nil {
			if z.ctx.Err() != nil {
				return z.ctx.Err()
			}
			return damaged(e)
		}
		var u uint64
		if e = binary.Read(r, binary.LittleEndian, &u); e != nil {
			if z.ctx.Err() != nil {
				return z.ctx.Err()
			}
			return damaged(e)
		}
		typ, e := r.ReadByte()
		if e != nil {
			if z.ctx.Err() != nil {
				return z.ctx.Err()
			}
			return damaged(e)
		}
		if e = z.countEntry(); e != nil {
			return e
		}
		if typ != 1 && typ != 3 {
			if typ != 2 {
				z.report.Skipped++
			}
			continue
		}
		size := int64(u)
		if size < -1 {
			return damaged(errors.New("Некорректный размер записи"))
		}
		src := &frameReader{r: r}
		entry := string(b)
		if typ == 3 {
			entry = path.Base(name)[:len(path.Base(name))-len(suffix)]
		}
		for strings.HasPrefix(entry, "./") {
			entry = strings.TrimPrefix(entry, "./")
		}
		rel, ok := zipPath(entry)
		target := path.Join(prefix, rel)
		if !ok || !validDirectory(target) {
			z.report.Skipped++
			if _, e = z.consume(src, io.Discard, size, z.budget); e != nil {
				return e
			}
			continue
		}
		nested := archiveSuffix(rel) != ""
		_, audio := formats[strings.ToLower(strings.TrimPrefix(path.Ext(rel), "."))]
		doc := !nested && releaseDocument(rel) && size > 0 && size <= maxReleaseDocument
		if doc {
			target = releaseDocumentTarget(target)
			room, err := z.releaseDocumentRoom(target)
			if err != nil {
				return err
			}
			doc = room
		}
		if !nested && (!audio && !doc || size > maxUpload) {
			z.report.Skipped++
			if _, e = z.consume(src, io.Discard, size, z.budget); e != nil {
				return e
			}
			continue
		}
		temp, e := randomName()
		if e != nil {
			return e
		}
		dst, e := z.work.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if e != nil {
			return e
		}
		limit := int64(maxUpload)
		if nested {
			limit = z.limits.upload
		} else if doc {
			limit = maxReleaseDocument
		}
		if size >= 0 {
			e = spaceCheck(dst, size)
		} else {
			e = spaceCheck(dst, 1)
		}
		var n int64
		if e == nil {
			n, e = z.consume(src, &spaceWriter{f: dst}, size, limit)
		}
		if e == nil && !src.done {
			e = damaged(io.ErrUnexpectedEOF)
		}
		if e == nil && nested {
			e = z.extractNamed(dst, n, rel, path.Dir(target), depth+1)
		}
		if e == nil && !nested {
			if _, ok = makeTrack("music", target, n); !doc && !ok {
				z.report.Skipped++
			} else {
				if e = dst.Chmod(0644); e == nil {
					e = z.publishEntry(temp, target, n, doc)
				}
			}
		}
		ce := dst.Close()
		re := z.work.Remove(temp)
		if ce != nil {
			return ce
		}
		if re != nil && !errors.Is(re, os.ErrNotExist) {
			return re
		}
		if e != nil {
			if nested && errors.Is(e, errDamagedZIP) && src.done {
				z.warn(target, true, e)
				continue
			}
			return fmt.Errorf("Запись %q: %w", rel, e)
		}
	}
}
func (z *zipImport) publishEntry(temp, target string, n int64, doc bool) error {
	if _, e := z.root.Lstat(target); e == nil {
		z.report.Duplicates++
		return nil
	} else if !errors.Is(e, os.ErrNotExist) && !errors.Is(e, unix.ENOTDIR) {
		return e
	}
	if e := z.root.MkdirAll(path.Dir(target), 0755); e != nil {
		if errors.Is(e, unix.ENOTDIR) || errors.Is(e, os.ErrExist) {
			z.report.Duplicates++
			return nil
		}
		return e
	}
	// Use a no-replace rename across two roots on the same filesystem.
	from, e := z.work.Open(".")
	if e != nil {
		return e
	}
	defer from.Close()
	to, e := z.root.Open(".")
	if e != nil {
		return e
	}
	defer to.Close()
	if e = unix.Renameat2(int(from.Fd()), temp, int(to.Fd()), target, unix.RENAME_NOREPLACE); e != nil {
		if errors.Is(e, os.ErrExist) {
			z.report.Duplicates++
			return nil
		}
		return e
	}
	if doc {
		z.report.Documents++
	} else {
		z.report.Tracks++
	}
	z.report.Bytes += n
	return nil
}
