package main

import (
	"bytes"
	"encoding/binary"
	"io"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

const maxTagBytes = 1 << 20

func safeTag(s string) string {
	if len(s) > 512 {
		return ""
	}
	return metadataText([]byte(s))
}
func yearTag(s string) string {
	s = strings.TrimSpace(s)
	if len(s) < 4 {
		return ""
	}
	n, e := strconv.Atoi(s[:4])
	if e != nil || n < 1000 || n > 9999 {
		return ""
	}
	if len(s) > 4 && s[4] != '-' && s[4] != '/' && s[4] != '.' && s[4] != ' ' {
		return ""
	}
	return s[:4]
}
func putTag(m *Metadata, key, value string) {
	if m.licenseTags != nil {
		collectEmbeddedLicense(m.licenseTags, key, value)
	}
	value = safeTag(value)
	if value == "" {
		return
	}
	switch strings.ToUpper(key) {
	case "TITLE", "TIT2":
		if m.Title == "" {
			m.Title = value
		}
	case "ARTIST", "TPE1":
		if m.Author == "" {
			m.Author = value
		}
	case "COMPOSER", "TCOM":
		if m.Author == "" {
			m.Author = value
		}
	case "DATE", "YEAR", "TYER", "TDRC":
		if m.Year == "" {
			m.Year = yearTag(value)
		}
	case "DEMOGROUP", "DEMO GROUP", "GROUP":
		if m.Group == "" {
			m.Group = value
		}
	case "PLATFORM":
		if m.Platform == "" {
			m.Platform = value
		}
	case "CHIP", "SOUNDCHIP":
		if m.Chip == "" {
			m.Chip = value
		}
	}
}
func latin1(b []byte) string {
	r := make([]rune, len(b))
	for i, v := range b {
		r[i] = rune(v)
	}
	return string(r)
}
func id3Text(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	var s string
	switch b[0] {
	case 0:
		s = latin1(b[1:])
	case 3:
		if !utf8.Valid(b[1:]) {
			return ""
		}
		s = string(b[1:])
	case 1, 2:
		order := binary.ByteOrder(binary.BigEndian)
		v := b[1:]
		if b[0] == 1 {
			if len(v) < 2 {
				return ""
			}
			switch {
			case v[0] == 0xff && v[1] == 0xfe:
				order = binary.LittleEndian
			case v[0] == 0xfe && v[1] == 0xff:
			default:
				return ""
			}
			v = v[2:]
		}
		if len(v)%2 != 0 {
			return ""
		}
		units := make([]uint16, len(v)/2)
		for i := range units {
			units[i] = order.Uint16(v[i*2:])
		}
		s = string(utf16.Decode(units))
	default:
		return ""
	}
	return strings.TrimRight(s, "\x00")
}
func syncSafe(b []byte) (int, bool) {
	if len(b) < 4 {
		return 0, false
	}
	n := 0
	for _, v := range b[:4] {
		if v&128 != 0 {
			return 0, false
		}
		n = n<<7 | int(v)
	}
	return n, true
}
func extractID3(r io.ReaderAt, size int64, m *Metadata) {
	var h [10]byte
	if _, e := r.ReadAt(h[:], 0); e == nil && string(h[:3]) == "ID3" && (h[3] == 3 || h[3] == 4) && h[5]&0xc0 == 0 {
		if n, ok := syncSafe(h[6:]); ok && n <= maxTagBytes && int64(n)+10 <= size {
			b := make([]byte, n)
			if _, e = r.ReadAt(b, 10); e == nil {
				// Artist has precedence over composer regardless of frame order.
				composer := ""
				for len(b) >= 10 {
					key := string(b[:4])
					if b[0] == 0 {
						break
					}
					var length int
					var valid bool
					if h[3] == 4 {
						length, valid = syncSafe(b[4:8])
					} else {
						length = int(binary.BigEndian.Uint32(b[4:8]))
						valid = length >= 0
					}
					if !valid || length > len(b)-10 {
						break
					}
					flags := b[9]
					frame := b[10 : 10+length]
					b = b[10+length:]
					if flags != 0 || len(frame) == 0 || len(frame) > 8192 {
						continue
					}
					switch key {
					case "TIT2", "TPE1", "TYER", "TDRC", "TCOP":
						putTag(m, key, id3Text(frame))
					case "TCOM":
						composer = id3Text(frame)
					case "WCOP":
						putTag(m, key, latin1(frame))
					case "TXXX":
						if k, v, ok := strings.Cut(id3Text(frame), "\x00"); ok {
							putTag(m, k, v)
						}
					}
				}
				putTag(m, "COMPOSER", composer)
			}
		}
	}
	if size >= 128 {
		var tail [128]byte
		if _, e := r.ReadAt(tail[:], size-128); e == nil && string(tail[:3]) == "TAG" {
			putTag(m, "TITLE", strings.TrimRight(latin1(tail[3:33]), "\x00 "))
			putTag(m, "ARTIST", strings.TrimRight(latin1(tail[33:63]), "\x00 "))
			putTag(m, "YEAR", string(tail[93:97]))
		}
	}
}
func vorbisTags(b []byte, m *Metadata) {
	take := func() (string, bool) {
		if len(b) < 4 {
			return "", false
		}
		n := uint64(binary.LittleEndian.Uint32(b))
		b = b[4:]
		if n > uint64(len(b)) {
			return "", false
		}
		s := string(b[:int(n)])
		b = b[int(n):]
		return s, true
	}
	if _, ok := take(); !ok || len(b) < 4 {
		return
	}
	count := binary.LittleEndian.Uint32(b)
	b = b[4:]
	if count > 10000 {
		return
	}
	composer := ""
	for i := uint32(0); i < count; i++ {
		s, ok := take()
		if !ok {
			return
		}
		if k, v, ok := strings.Cut(s, "="); ok {
			if strings.EqualFold(k, "composer") {
				composer = v
			} else {
				putTag(m, k, v)
			}
		}
	}
	putTag(m, "COMPOSER", composer)
}
func extractFLAC(r io.ReaderAt, size int64, m *Metadata) {
	var h [4]byte
	if _, e := r.ReadAt(h[:], 0); e != nil || string(h[:]) != "fLaC" {
		return
	}
	for offset := int64(4); offset+4 <= size && offset < maxTagBytes; {
		if _, e := r.ReadAt(h[:], offset); e != nil {
			return
		}
		n := int64(h[1])<<16 | int64(h[2])<<8 | int64(h[3])
		offset += 4
		if n > size-offset || n > maxTagBytes-offset {
			return
		}
		if h[0]&127 == 4 {
			b := make([]byte, int(n))
			if _, e := r.ReadAt(b, offset); e == nil {
				vorbisTags(b, m)
			}
			return
		}
		if h[0]&128 != 0 {
			return
		}
		offset += n
	}
}
func extractOgg(r io.ReaderAt, size int64, m *Metadata) {
	// Only read the initial logical stream, and at most one MiB of header pages.
	var packet []byte
	var serial uint32
	pages := 0
	for offset := int64(0); offset+27 <= size && offset < maxTagBytes; {
		var h [27]byte
		if _, e := r.ReadAt(h[:], offset); e != nil || string(h[:4]) != "OggS" || h[4] != 0 {
			return
		}
		s := binary.LittleEndian.Uint32(h[14:18])
		if pages == 0 {
			serial = s
		} else if s != serial {
			return
		}
		pages++
		offset += 27
		segments := make([]byte, int(h[26]))
		if _, e := r.ReadAt(segments, offset); e != nil {
			return
		}
		offset += int64(len(segments))
		for _, n := range segments {
			if offset+int64(n) > size || offset+int64(n) > maxTagBytes || len(packet)+int(n) > maxTagBytes {
				return
			}
			start := len(packet)
			packet = append(packet, make([]byte, int(n))...)
			if _, e := r.ReadAt(packet[start:], offset); e != nil {
				return
			}
			offset += int64(n)
			if n < 255 {
				if bytes.HasPrefix(packet, []byte("OpusTags")) {
					vorbisTags(packet[8:], m)
					return
				}
				if bytes.HasPrefix(packet, []byte("\x03vorbis")) {
					vorbisTags(packet[7:], m)
					return
				}
				packet = packet[:0]
			}
		}
	}
}

// MP4 atoms are traversed by offset, without reading the media payload.
func extractMP4(r io.ReaderAt, size int64, m *Metadata) {
	var count int
	var walk func(int64, int64, int, string)
	composer := ""
	walk = func(start, end int64, depth int, parent string) {
		if depth > 7 {
			return
		}
		for off := start; off+8 <= end && count < 10000; {
			count++
			var h [16]byte
			if _, e := r.ReadAt(h[:8], off); e != nil {
				return
			}
			n := int64(binary.BigEndian.Uint32(h[:4]))
			head := int64(8)
			key := string(h[4:8])
			if n == 1 {
				if _, e := r.ReadAt(h[8:], off+8); e != nil {
					return
				}
				u := binary.BigEndian.Uint64(h[8:])
				if u > uint64(end-off) {
					return
				}
				n = int64(u)
				head = 16
			} else if n == 0 {
				n = end - off
			}
			if n < head || n > end-off {
				return
			}
			a, b := off+head, off+n
			switch {
			case key == "moov" && depth == 0, key == "udta" && parent == "moov", key == "ilst" && parent == "meta":
				walk(a, b, depth+1, key)
			case key == "meta" && (parent == "udta" || parent == "moov"):
				if b-a >= 4 {
					walk(a+4, b, depth+1, key)
				}
			case parent == "ilst":
				walk(a, b, depth+1, key)
			case key == "data" && b-a >= 8 && b-a <= 8192:
				buf := make([]byte, int(b-a))
				if _, e := r.ReadAt(buf, a); e == nil && binary.BigEndian.Uint32(buf[:4]) == 1 {
					s := string(buf[8:])
					switch parent {
					case "\xa9nam":
						putTag(m, "TITLE", s)
					case "\xa9ART":
						putTag(m, "ARTIST", s)
					case "\xa9wrt":
						composer = s
					case "\xa9day":
						putTag(m, "DATE", s)
					case "cprt", "\xa9cpy":
						putTag(m, "COPYRIGHT", s)
					}
				}
			}
			off += n
		}
	}
	var h [8]byte
	if _, e := r.ReadAt(h[:], 0); e != nil || string(h[4:]) != "ftyp" {
		return
	}
	walk(0, size, 0, "")
	putTag(m, "COMPOSER", composer)
}
func extractRIFF(r io.ReaderAt, size int64, m *Metadata) {
	var h [12]byte
	if _, e := r.ReadAt(h[:], 0); e != nil || string(h[:4]) != "RIFF" || string(h[8:]) != "WAVE" {
		return
	}
	end := min(size, 8+int64(binary.LittleEndian.Uint32(h[4:8])))
	count := 0
	for off := int64(12); off+8 <= end && count < 10000; {
		count++
		if _, e := r.ReadAt(h[:8], off); e != nil {
			return
		}
		n := int64(binary.LittleEndian.Uint32(h[4:8]))
		a := off + 8
		b := a + n
		if b > end {
			return
		}
		if string(h[:4]) == "LIST" && n >= 4 && n <= maxTagBytes {
			buf := make([]byte, int(n))
			if _, e := r.ReadAt(buf, a); e == nil && string(buf[:4]) == "INFO" {
				for buf = buf[4:]; len(buf) >= 8; {
					key := string(buf[:4])
					l := int64(binary.LittleEndian.Uint32(buf[4:8]))
					if l > int64(len(buf)-8) {
						break
					}
					v := strings.TrimRight(string(buf[8:8+int(l)]), "\x00")
					switch key {
					case "INAM":
						putTag(m, "TITLE", v)
					case "IART":
						putTag(m, "ARTIST", v)
					case "ICRD":
						putTag(m, "DATE", v)
					case "ICOP":
						putTag(m, "COPYRIGHT", v)
					}
					l += l % 2
					if l > int64(len(buf)-8) {
						break
					}
					buf = buf[8+int(l):]
				}
			}
		}
		off = b + n%2
	}
}
