package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// Read documented metadata fields, never search arbitrary packed pattern,
// PCM sample or executable bytes. All sizes and offsets are bounded.
func retroRightsTags(t Track, r io.ReaderAt) (result []embeddedLicenseTag) {
	size := t.Size
	reads, budget := 0, int64(1<<20)
	read := func(off, n int64) []byte {
		if off < 0 || n <= 0 || n > 65536 || off > size || n > size-off || reads >= 4096 || n > budget {
			return nil
		}
		reads++
		budget -= n
		b := make([]byte, int(n))
		if _, e := r.ReadAt(b, off); e != nil {
			return nil
		}
		return b
	}
	le16 := func(b []byte) int64 { return int64(binary.LittleEndian.Uint16(b)) }
	le32 := func(b []byte) int64 { return int64(binary.LittleEndian.Uint32(b)) }
	var tags []embeddedLicenseTag
	add := func(key, value string) {
		if value != "" && len(tags) < 1024 {
			tags = append(tags, embeddedLicenseTag{key, value})
		}
	}
	// Keep the entire multiline message (including neighboring conditions).
	decode := func(b []byte) string {
		b = bytes.TrimRight(b, "\x00 ")
		b = bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
		b = bytes.ReplaceAll(b, []byte("\r"), []byte("\n"))
		var out []string
		for _, line := range bytes.Split(b, []byte("\n")) {
			line = bytes.ReplaceAll(line, []byte("\t"), []byte(" "))
			s := legacyTag(line)
			if s != "" {
				out = append(out, s)
			}
		}
		return strings.Join(out, "\n")
	}
	cstr := func(off int64) string {
		b := read(off, min(int64(8192), size-off))
		if i := bytes.IndexByte(b, 0); i >= 0 {
			return decode(b[:i])
		}
		return ""
	}
	var names []string
	defer func() {
		if len(names) > 0 {
			result = append(result, embeddedLicenseTag{fmt.Sprintf("%s instrument/sample names", strings.ToUpper(t.Format)), strings.Join(names, "\n")})
		}
	}()

	name := func(b []byte) {
		if s := decode(b); s != "" && len(names) < 1024 {
			names = append(names, s)
		}
	}
	switch t.Format {
	case "mod", "m15", "nst", "stk":
		// Reuse the existing signature/15-instrument validation, then inspect
		// only the sample-name slots, not the sample payload.
		h := read(0, min(size, 1084))
		if len(h) < 600 {
			return nil
		}
		var m Metadata
		extractMOD(r, size, &m)
		if m.Title == "" && !(len(h) >= 1084 && mod31Signature(string(h[1080:1084]))) {
			return nil
		}
		count := 15
		if len(h) >= 1084 && mod31Signature(string(h[1080:1084])) {
			count = 31
		}
		add("MOD title", decode(h[:20]))
		for i := 0; i < count; i++ {
			name(h[20+i*30 : 42+i*30])
		}
	case "it", "mptm":
		h := read(0, 192)
		if len(h) != 192 || string(h[:4]) != "IMPM" {
			return nil
		}
		add("IT title", decode(h[4:30]))
		if le16(h[46:48])&1 != 0 {
			n, off := le16(h[54:56]), le32(h[56:60])
			if n > 0 && n <= 8192 && off >= 192 {
				add("IT song message", decode(read(off, n)))
			}
		}
		ord, ins, smp := le16(h[32:34]), le16(h[34:36]), le16(h[36:38])
		if ord > 4096 || ins > 256 || smp > 256 {
			return tags
		}
		table := read(192+ord, 4*(ins+smp))
		if table == nil {
			return tags
		}
		for i := int64(0); i < ins+smp; i++ {
			off := le32(table[4*i : 4*i+4])
			if off < 192+ord+4*(ins+smp) {
				continue
			}
			v := read(off, 46)
			if len(v) < 46 {
				continue
			}
			if i < ins && string(v[:4]) == "IMPI" {
				if n := read(off+32, 26); n != nil {
					name(n)
				}
			}
			if i >= ins && string(v[:4]) == "IMPS" {
				if n := read(off+20, 26); n != nil {
					name(n)
				}
			}
		}
	case "s3m":
		h := read(0, 96)
		if len(h) != 96 || string(h[44:48]) != "SCRM" || h[29] != 16 {
			return nil
		}
		add("S3M title", decode(h[:28]))
		ord, ins := le16(h[32:34]), le16(h[34:36])
		if ord > 4096 || ins > 256 {
			return tags
		}
		table := read(96+ord, 2*ins)
		for i := int64(0); table != nil && i < ins; i++ {
			off := 16 * le16(table[2*i:2*i+2])
			if off < 96+ord+2*ins {
				continue
			}
			v := read(off, 80)
			if len(v) == 80 && (string(v[76:80]) == "SCRS" || string(v[76:80]) == "SCRI") {
				name(v[48:76])
			}
		}
	case "xm":
		h := read(0, 80)
		if len(h) != 80 || string(h[:17]) != "Extended Module: " || h[37] != 0x1a {
			return nil
		}
		add("XM title", decode(h[17:37]))
		// XM 1.04 puts patterns first, followed by instruments and their samples.
		if le16(h[58:60]) != 0x104 {
			return tags
		}
		off := 60 + le32(h[60:64])
		patterns, ins := le16(h[70:72]), le16(h[72:74])
		if off < 80 || off > size || patterns > 256 || ins > 256 {
			return tags
		}
		for i := int64(0); i < patterns; i++ {
			p := read(off, 9)
			if len(p) != 9 {
				return tags
			}
			head := le32(p[:4])
			if head < 9 || head > size-off {
				return tags
			}
			off += head + le16(p[7:9])
			if off > size {
				return tags
			}
		}
		for i := int64(0); i < ins; i++ {
			h := read(off, 29)
			if len(h) != 29 {
				return tags
			}
			n := le32(h[:4])
			if n < 29 || n > size-off {
				return tags
			}
			name(h[4:26])
			samples := le16(h[27:29])
			if samples > 256 || len(names) > 1024 {
				return tags
			}
			if samples == 0 {
				off += n
				continue
			}
			v := read(off+29, 4)
			if len(v) != 4 || n < 33 {
				return tags
			}
			sh := le32(v)
			if sh < 40 || sh > 4096 {
				return tags
			}
			off += n
			var data int64
			if samples*sh > size-off {
				return tags
			}
			for j := int64(0); j < samples; j++ {
				s := read(off+j*sh, 40)
				if len(s) != 40 {
					return tags
				}
				name(s[18:40])
				data += le32(s[:4])
				if data > size {
					return tags
				}
			}
			off += samples * sh
			if data > size-off {
				return tags
			}
			off += data
		}
		// OpenMPT / ModPlug trailing text chunk, when it follows valid XM data.
		for i := 0; i < 32 && off+8 <= size; i++ {
			h := read(off, 8)
			if len(h) != 8 {
				break
			}
			n := le32(h[4:])
			if n > size-off-8 {
				break
			}
			if string(h[:4]) == "text" && n <= 8192 {
				add("XM song message", decode(read(off+8, n)))
			}
			off += 8 + n
		}
	case "pt3", "ts":
		h := read(0, 99)
		if len(h) == 99 && (bytes.HasPrefix(h, []byte("ProTracker 3.")) || bytes.HasPrefix(h, []byte("Vortex Tracker"))) {
			add("PT3 title/author", decode(h[30:98]))
		}
	case "pt1", "pt2", "stc", "psc", "asc", "as0", "stp", "mtm", "stm", "nsf", "spc", "gbs":
		// Read previously validated fixed metadata fields for these formats.
		// They generally do not have a dedicated license field.
		add("title", t.Title)
		add("author", t.Author)
	case "sid":
		h := read(0, 118)
		if len(h) != 118 || (string(h[:4]) != "PSID" && string(h[:4]) != "RSID") {
			return nil
		}
		version, off := binary.BigEndian.Uint16(h[4:6]), int64(binary.BigEndian.Uint16(h[6:8]))
		if version < 1 || version > 4 || off < 118 || off >= size {
			return nil
		}
		add("SID title", decode(h[22:54]))
		add("SID author", decode(h[54:86]))
		add("SID released", decode(h[86:118]))
	case "ay":
		h := read(0, 20)
		if len(h) != 20 || string(h[:8]) != "ZXAYEMUL" {
			return nil
		}
		for _, p := range []struct {
			offset int
			key    string
		}{{12, "AY author"}, {14, "AY misc"}} {
			delta := int64(int16(binary.BigEndian.Uint16(h[p.offset : p.offset+2])))
			if delta != 0 {
				add(p.key, cstr(int64(p.offset)+delta))
			}
		}
	case "ym":
		h := read(0, 34)
		if len(h) != 34 || (string(h[:4]) != "YM5!" && string(h[:4]) != "YM6!") || string(h[4:12]) != "LeOnArD!" {
			return nil
		}
		off := 34 + int64(binary.BigEndian.Uint16(h[32:34]))
		drums := binary.BigEndian.Uint16(h[20:22])
		if drums > 256 {
			return nil
		}
		for i := 0; i < int(drums); i++ {
			v := read(off, 4)
			if len(v) != 4 {
				return nil
			}
			off += 4 + int64(binary.BigEndian.Uint32(v))
			if off > size {
				return nil
			}
		}
		for _, key := range []string{"YM title", "YM author", "YM comment"} {
			b := read(off, min(int64(8192), size-off))
			i := bytes.IndexByte(b, 0)
			if i < 0 {
				break
			}
			add(key, decode(b[:i]))
			off += int64(i + 1)
		}
	case "vtx":
		h := read(0, 16)
		if len(h) != 16 {
			return nil
		}
		if string(h[:2]) == "ay" || string(h[:2]) == "ym" {
			off := int64(16)
			for _, key := range []string{"VTX title", "VTX author", "VTX source", "VTX tracker", "VTX comment"} {
				b := read(off, min(int64(8192), size-off))
				i := bytes.IndexByte(b, 0)
				if i < 0 {
					break
				}
				add(key, decode(b[:i]))
				off += int64(i + 1)
			}
		}
	}
	return tags
}
func mod31Signature(sig string) bool {
	if len(sig) != 4 {
		return false
	}
	switch sig {
	case "M.K.", "M!K!", "M&K!", "N.T.", "FLT4", "FLT8", "OKTA", "OCTA", "CD81", "FA04", "FA06", "FA08", "TDZ1", "TDZ2", "TDZ3":
		return true
	}
	return sig[0] >= '1' && sig[0] <= '9' && (sig[1:] == "CHN" || sig[1] >= '0' && sig[1] <= '9' && (sig[2:] == "CH" || sig[2:] == "CN"))
}

var retroRightsWords = regexp.MustCompile(`(?i)\b(?:license[ds]?|licence[ds]?|public domain|creative commons|cc[- ]by|cc0|freeware|shareware|free (?:to|for) (?:use|distribut\w*|copy)|non[- ]commercial|permission|all rights reserved|spdx)\b|лицензи|все права защищены|свободное распространение`)

func retroLicenseHint(text string) string {
	lower := strings.ToLower(text)
	if strings.Contains(lower, "all rights reserved") || strings.Contains(lower, "все права защищены") {
		return "reserved"
	}
	if lic := detectLicense(text); lic != "" {
		return lic
	}
	if retroRightsWords.MatchString(text) || extraRightsWords.MatchString(text) {
		return "unknown"
	}
	return ""
}
