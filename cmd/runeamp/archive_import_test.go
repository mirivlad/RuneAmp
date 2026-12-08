package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func gzData(t *testing.T, b []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	g := gzip.NewWriter(&out)
	if _, e := g.Write(b); e != nil {
		t.Fatal(e)
	}
	if e := g.Close(); e != nil {
		t.Fatal(e)
	}
	return out.Bytes()
}
func tarData(t *testing.T) []byte {
	t.Helper()
	var out bytes.Buffer
	w := tar.NewWriter(&out)
	for _, v := range []struct {
		name string
		b    []byte
		typ  byte
		link string
	}{
		{"./Album/track.mp3", []byte("music"), tar.TypeReg, ""}, {"Album/inside.zip", zipData(t, zipEntry{"next.sid.gz", gzData(t, []byte("sid test")), 0}), tar.TypeReg, ""},
		{"../escape.mp3", []byte("escape"), tar.TypeReg, ""}, {"Album/link.mp3", nil, tar.TypeSymlink, "/etc/passwd"}, {"Album/hard.mp3", nil, tar.TypeLink, "Album/track.mp3"},
	} {
		h := &tar.Header{Name: v.name, Mode: 0644, Size: int64(len(v.b)), Typeflag: v.typ, Linkname: v.link}
		if e := w.WriteHeader(h); e != nil {
			t.Fatal(e)
		}
		if _, e := w.Write(v.b); e != nil {
			t.Fatal(e)
		}
	}
	if e := w.Close(); e != nil {
		t.Fatal(e)
	}
	return out.Bytes()
}
func needReader(t *testing.T) {
	t.Helper()
	if _, e := exec.LookPath("runeamp-archive-reader"); e != nil {
		t.Skip("libarchive helper not built")
	}
}
func TestMixedArchiveFormats(t *testing.T) {
	needReader(t)
	a := setup(t)
	a.musicWritable = true
	for _, c := range []struct {
		name string
		data []byte
		base string
	}{
		{"Mixed.tar", tarData(t), "Mixed"}, {"Compressed.tar.gz", gzData(t, tarData(t)), "Compressed"}, {"Single.sid.gz", gzData(t, []byte("sid test")), "Single.sid"},
	} {
		w := zipRequest(t, a, ".", c.name, c.data)
		if w.Code != 200 {
			t.Fatal(c.name, w.Code, w.Body.String())
		}
		if c.base == "Single.sid" {
			if b, e := a.roots["music"].ReadFile(c.base + "/Single.sid"); e != nil || string(b) != "sid test" {
				t.Fatal(e, string(b))
			}
			continue
		}
		for _, p := range []string{"Album/track.mp3", "Album/next.sid"} {
			if _, e := a.roots["music"].ReadFile(c.base + "/" + p); e != nil {
				t.Fatal(c.name, p, e)
			}
		}
		for _, p := range []string{"escape.mp3", "Album/link.mp3", "Album/hard.mp3"} {
			if _, e := a.roots["music"].Lstat(c.base + "/" + p); e == nil {
				t.Fatal("unsafe output", p)
			}
		}
	}
}
func TestArchiveJob(t *testing.T) {
	needReader(t)
	a := setup(t)
	a.musicWritable = true
	var b bytes.Buffer
	m := multipart.NewWriter(&b)
	f, _ := m.CreateFormFile("file", "Job.tar.gz")
	f.Write(gzData(t, tarData(t)))
	m.Close()
	r := httptest.NewRequest("POST", "/api/import-archive?dir=.", &b)
	r.Header.Set("Content-Type", m.FormDataContentType())
	w := httptest.NewRecorder()
	a.importZIP(w, r)
	if w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	var j archiveStatus
	if e := json.Unmarshal(w.Body.Bytes(), &j); e != nil || j.ID == "" {
		t.Fatal(e, j)
	}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		s := a.archiveCurrent().snapshot()
		switch s.State {
		case "done":
			if s.Report.Tracks != 2 || s.Indexed != 2 || s.Entries < 5 {
				t.Fatal(s)
			}
			return
		case "failed", "cancelled":
			t.Fatal(s)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("job timeout")
}
func TestArchiveLimitsAndCancel(t *testing.T) {
	needReader(t)
	a := setup(t)
	a.musicWritable = true
	t.Setenv("RUNEAMP_ARCHIVE_ENTRIES", "2")
	if w := zipRequest(t, a, ".", "Limit.tar", tarData(t)); w.Code != 422 {
		t.Fatal(w.Code, w.Body.String())
	}
	if _, e := a.roots["music"].Lstat("Limit"); e == nil {
		t.Fatal("partial publication")
	}
	j, ok := a.startArchive("cancel", func(ctx context.Context, w http.ResponseWriter, j *archiveJob) { <-ctx.Done() }, func() {})
	if !ok {
		t.Fatal("job not started")
	}
	j.cancel()
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); {
		if j.snapshot().State == "cancelled" {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal(j.snapshot())
}
func TestLargeZIP64(t *testing.T) {
	needReader(t)
	a := setup(t)
	a.musicWritable = true
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for i := 0; i < 66000; i++ {
		if _, e := w.CreateHeader(&zip.FileHeader{Name: fmt.Sprintf("ignored/%06d.txt", i), Method: zip.Store}); e != nil {
			t.Fatal(e)
		}
	}
	f, e := w.Create("tone.mp3")
	if e != nil {
		t.Fatal(e)
	}
	f.Write([]byte("music"))
	if e = w.Close(); e != nil {
		t.Fatal(e)
	}
	r := zipRequest(t, a, ".", "Large.zip", b.Bytes())
	if r.Code != 200 {
		t.Fatal(r.Code, r.Body.String())
	}
	var report zipReport
	if e = json.Unmarshal(r.Body.Bytes(), &report); e != nil || report.Tracks != 1 || report.Skipped != 66000 {
		t.Fatal(e, report)
	}
}
func TestSevenZip(t *testing.T) {
	needReader(t)
	fixture, e := exec.LookPath("runeamp-archive-fixture")
	if e != nil {
		t.Skip("7z fixture writer not built")
	}
	p := filepath.Join(t.TempDir(), "tones.7z")
	count := "32"
	if os.Getenv("RUNEAMP_LARGE_ARCHIVE_TEST") == "1" {
		count = "55001"
	}
	if out, e := exec.Command(fixture, p, count).CombinedOutput(); e != nil {
		t.Fatal(e, string(out))
	}
	data, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}
	a := setup(t)
	a.musicWritable = true
	started := time.Now()
	r := zipRequest(t, a, ".", "HVSC.7z", data)
	if r.Code != 200 {
		t.Fatal(r.Code, r.Body.String())
	}
	var report zipReport
	if e = json.Unmarshal(r.Body.Bytes(), &report); e != nil || fmt.Sprint(report.Tracks) != count || len(a.tracks) != report.Tracks {
		t.Fatal(e, report, len(a.tracks))
	}
	t.Logf("7z entries=%d archive=%d bytes extracted=%d elapsed=%v", report.Tracks, len(data), report.Bytes, time.Since(started))
}

func rarData(name string, data []byte) []byte {
	var b bytes.Buffer
	b.Write([]byte{'R', 'a', 'r', '!', 0x1a, 7, 0})
	head := func(typ byte, flags uint16, body []byte) {
		h := make([]byte, 5+len(body))
		h[0] = typ
		binary.LittleEndian.PutUint16(h[1:], flags)
		binary.LittleEndian.PutUint16(h[3:], uint16(len(h)+2))
		copy(h[5:], body)
		binary.Write(&b, binary.LittleEndian, uint16(crc32.ChecksumIEEE(h)))
		b.Write(h)
	}
	head(0x73, 0, make([]byte, 6))
	f := make([]byte, 25+len(name))
	binary.LittleEndian.PutUint32(f, uint32(len(data)))
	binary.LittleEndian.PutUint32(f[4:], uint32(len(data)))
	f[8] = 3
	binary.LittleEndian.PutUint32(f[9:], crc32.ChecksumIEEE(data))
	f[17] = 20
	f[18] = 0x30
	binary.LittleEndian.PutUint16(f[19:], uint16(len(name)))
	binary.LittleEndian.PutUint32(f[21:], 0100644)
	copy(f[25:], name)
	head(0x74, 0x8000, f)
	b.Write(data)
	head(0x7b, 0, nil)
	return b.Bytes()
}
func TestAdditionalArchiveFormats(t *testing.T) {
	needReader(t)
	a := setup(t)
	a.musicWritable = true
	for _, c := range []struct {
		tool, ext string
		args      []string
	}{{"bzip2", "bz2", []string{"-c"}}, {"xz", "xz", []string{"-c"}}, {"zstd", "zst", []string{"-q", "-c"}}} {
		if _, e := exec.LookPath(c.tool); e != nil {
			t.Log("missing compressor", c.tool)
			continue
		}
		for _, archive := range []bool{false, true} {
			name := "tone.sid." + c.ext
			data := []byte("sid test")
			if archive {
				name = "pack.tar." + c.ext
				data = tarData(t)
			}
			cmd := exec.Command(c.tool, c.args...)
			cmd.Stdin = bytes.NewReader(data)
			b, e := cmd.Output()
			if e != nil {
				t.Fatal(e)
			}
			// Give each test its own top-level directory.
			name = c.ext + "-" + name
			w := zipRequest(t, a, ".", name, b)
			if w.Code != 200 {
				t.Fatal(name, w.Code, w.Body.String())
			}
		}
	}
	w := zipRequest(t, a, ".", "Test.rar", rarData("tone.sid", []byte("sid test")))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if b, e := a.roots["music"].ReadFile("Test/tone.sid"); e != nil || string(b) != "sid test" {
		t.Fatal(e, string(b))
	}
}
