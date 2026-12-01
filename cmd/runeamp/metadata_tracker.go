package main

import (
	"bytes"
	"encoding/binary"
	"io"
)

// ASC v0/v1 optional 63-byte compiler information before the pattern table.
// Read only the explicit compiler signature and fixed title/author fields.
func extractASC(r io.ReaderAt, size int64, format string, m *Metadata) {
	var h [9]byte
	if _, e := r.ReadAt(h[:], 0); e != nil {
		return
	}
	shifts := []int{1, 0}
	if format == "as0" {
		shifts = []int{0}
	}
	for _, shift := range shifts {
		head := 8 + shift
		count := int(h[7+shift])
		pat := int(binary.LittleEndian.Uint16(h[1+shift:]))
		samples := int(binary.LittleEndian.Uint16(h[3+shift:]))
		ornaments := int(binary.LittleEndian.Uint16(h[5+shift:]))
		off := head + count
		if h[0] == 0 || count == 0 || off+63 > pat || pat+6 > samples || samples+64 > ornaments || int64(ornaments+64) > size {
			continue
		}
		var tag [63]byte
		if _, e := r.ReadAt(tag[:], int64(off)); e != nil {
			continue
		}
		if !bytes.HasPrefix(tag[:], []byte("ASM COMPILATION OF ")) {
			continue
		}
		// The documented compiler block consists of a 19-byte marker,
		// a 20-byte title, a four-byte " BY " separator, and 20-byte author.
		if !bytes.EqualFold(tag[39:43], []byte(" BY ")) {
			continue
		}
		m.Title, m.Author = legacyTag(tag[19:39]), legacyTag(tag[43:63])
		return
	}
}
func extractSTP(r io.ReaderAt, size int64, m *Metadata) {
	var b [63]byte
	if _, e := r.ReadAt(b[:], 0); e != nil {
		return
	}
	if b[0] == 0 || !bytes.HasPrefix(b[10:], []byte("KSA SOFTWARE COMPILATION OF ")) {
		return
	}
	// The optional compiler information is 53 bytes (28-byte marker and a
	// single 25-byte text field), not separate author/year fields.
	for i := 1; i < 9; i += 2 {
		v := int64(binary.LittleEndian.Uint16(b[i : i+2]))
		if v < 63 || v >= size {
			return
		}
	}
	m.Title = legacyTag(b[38:63])
}
func extractMOD(r io.ReaderAt, size int64, m *Metadata) {
	var h [1084]byte
	n, _ := r.ReadAt(h[:], 0)
	if n >= 1084 {
		sig := string(h[1080:1084])
		known := map[string]bool{"M.K.": true, "M!K!": true, "M&K!": true, "N.T.": true, "FLT4": true, "FLT8": true, "OKTA": true, "OCTA": true, "CD81": true, "FA04": true, "FA06": true, "FA08": true, "TDZ1": true, "TDZ2": true, "TDZ3": true}
		if known[sig] || (sig[0] >= '1' && sig[0] <= '9' && sig[1:] == "CHN") || (sig[0] >= '1' && sig[0] <= '9' && sig[1] >= '0' && sig[1] <= '9' && (sig[2:] == "CH" || sig[2:] == "CN")) {
			m.Title = legacyTag(h[:20])
			return
		}
	}
	// Original Soundtracker: 15 instruments, no magic. Check the complete
	// header and declared minimum pattern/sample size before accepting a title.
	if n < 600 || h[470] == 0 || h[470] > 128 {
		return
	}
	total := int64(600)
	for i := 0; i < 15; i++ {
		s := h[20+30*i : 50+30*i]
		if s[24] > 15 || s[25] > 64 {
			return
		}
		total += 2 * int64(binary.BigEndian.Uint16(s[22:24]))
	}
	maxPattern := byte(0)
	for _, v := range h[472 : 472+int(h[470])] {
		if v > 63 {
			return
		}
		if v > maxPattern {
			maxPattern = v
		}
	}
	total += 1024 * (int64(maxPattern) + 1)
	if total <= size {
		m.Title = legacyTag(h[:20])
	}
}
