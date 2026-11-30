package main

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"io"
	"strconv"
	"strings"
	"unicode/utf16"
)

func retroStrings(r io.ReaderAt, off, size int64, count int) []string {
	if off < 0 || off >= size {
		return nil
	}
	b := make([]byte, int(min(size-off, 8192)))
	n, _ := r.ReadAt(b, off)
	b = b[:n]
	out := make([]string, 0, count)
	for len(out) < count {
		idx := bytes.IndexByte(b, 0)
		if idx < 0 {
			return nil
		}
		out = append(out, legacyTag(b[:idx]))
		b = b[idx+1:]
	}
	return out
}
func extractRegisters(r io.ReaderAt, size int64, format string, m *Metadata) {
	var h [34]byte
	n, _ := r.ReadAt(h[:], 0)
	b := h[:n]
	if format == "vtx" && n >= 17 {
		newer := string(b[:2]) == "ay" || string(b[:2]) == "ym"
		older := string(b[:2]) == "AY" || string(b[:2]) == "YM"
		if !newer && !older {
			return
		}
		off, count := int64(14), 2
		if newer {
			off, count = 16, 5
		}
		tags := retroStrings(r, off, size, count)
		if tags == nil {
			return
		}
		m.Title, m.Author = tags[0], tags[1]
		if newer {
			year := int(binary.LittleEndian.Uint16(b[10:12]))
			if year >= 1000 && year <= 9999 {
				m.Year = strconv.Itoa(year)
			}
		}
		if strings.EqualFold(string(b[:2]), "ay") {
			m.Chip = "AY-3-8910"
		} else {
			m.Chip = "YM2149"
		}
	}
	if format == "ym" && n >= 34 && (string(b[:4]) == "YM5!" || string(b[:4]) == "YM6!") && string(b[4:12]) == "LeOnArD!" && binary.BigEndian.Uint16(b[20:22]) == 0 {
		tags := retroStrings(r, int64(34+int(binary.BigEndian.Uint16(b[32:34]))), size, 3)
		if tags != nil {
			m.Title, m.Author, m.Chip = tags[0], tags[1], "YM2149"
		}
	}
}
func extractVGM(r io.ReaderAt, size int64, m *Metadata) {
	var h [24]byte
	if _, e := r.ReadAt(h[:], 0); e != nil || string(h[:4]) != "Vgm " {
		return
	}
	offset := int64(binary.LittleEndian.Uint32(h[20:24]))
	if offset == 0 {
		return
	}
	offset += 20
	if offset+12 > size {
		return
	}
	if _, e := r.ReadAt(h[:12], offset); e != nil || string(h[:4]) != "Gd3 " || binary.LittleEndian.Uint32(h[4:8]) != 0x100 {
		return
	}
	length := int64(binary.LittleEndian.Uint32(h[8:12]))
	if length <= 0 || length > maxTagBytes || length%2 != 0 || offset+12+length > size {
		return
	}
	b := make([]byte, int(length))
	if _, e := r.ReadAt(b, offset+12); e != nil {
		return
	}
	decodeGD3(b, m)
}

func decodeGD3(b []byte, m *Metadata) {
	tags := make([]string, 0, 9)
	var units []uint16
	for i := 0; i < len(b) && len(tags) < 9; i += 2 {
		c := binary.LittleEndian.Uint16(b[i:])
		if c == 0 {
			tags = append(tags, safeTag(string(utf16.Decode(units))))
			units = units[:0]
		} else {
			units = append(units, c)
		}
	}
	if len(tags) != 9 {
		return
	}
	pick := func(a, b string) string {
		if a != "" {
			return a
		}
		return b
	}
	m.Title = pick(tags[0], tags[1])
	m.Platform = pick(tags[4], tags[5])
	m.Author = pick(tags[6], tags[7])
	m.Year = yearTag(tags[8])
}
func extractVGZ(r io.Reader, m *Metadata) {
	// Stream over the audio data with a hard decompression budget, not a whole-file allocation.
	z, e := gzip.NewReader(r)
	if e != nil {
		return
	}
	defer z.Close()
	const maxVGM = 16 << 20
	var h [24]byte
	if _, e = io.ReadFull(z, h[:]); e != nil || string(h[:4]) != "Vgm " {
		return
	}
	offset := int64(binary.LittleEndian.Uint32(h[20:24]))
	if offset == 0 {
		return
	}
	offset += 20
	if offset < 24 || offset+12 > maxVGM {
		return
	}
	if _, e = io.CopyN(io.Discard, z, offset-24); e != nil {
		return
	}
	if _, e = io.ReadFull(z, h[:12]); e != nil || string(h[:4]) != "Gd3 " || binary.LittleEndian.Uint32(h[4:8]) != 0x100 {
		return
	}
	length := int64(binary.LittleEndian.Uint32(h[8:12]))
	if length <= 0 || length > maxTagBytes || length%2 != 0 || offset+12+length > maxVGM {
		return
	}
	b := make([]byte, int(length))
	if _, e = io.ReadFull(z, b); e != nil {
		return
	}
	decodeGD3(b, m)
}
