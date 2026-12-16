package main

import (
	"bytes"
	"encoding/binary"
	"io"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// This narrow first implementation recognizes a complete work-level
// declaration in the dedicated IT song message. A license mention in
// sample names, a URL alone, or a statement about third-party samples is
// not a grant. Read the raw bounded message, not a shortened display hint.
var itWorkCopyright = regexp.MustCompile(`(?i)^this work is \(c\) [0-9]{4} by (.{1,120}?) and is licensed under (?:a |the )?(.+)$`)
var itWorkBy = regexp.MustCompile(`(?i)^by (.{1,120})$`)
var itWorkLicense = regexp.MustCompile(`(?i)^licensed under (?:a |the )?(.+)$`)
var ccWorkURL = regexp.MustCompile(`^https://creativecommons\.org/licenses/(by(?:-nc-sa|-sa|-nc)?)/(1\.0|2\.0|2\.5|3\.0|4\.0)/?$`)
var itBlankParagraph = regexp.MustCompile(`\n[ \t]*\n+`)
var extraRightsWords = regexp.MustCompile(`(?i)\b(?:copyright|restriction[s]?|rights reserved|not licensed|not permitted|not allowed|no redistribution|no distribution|no copying|do not distribute|do not redistribute|no commercial use|personal use only|only for personal use|not for distribution|not for redistribution|contact (?:me|the author) for permission|unless authorized|prohibit\w*|forbid(?:den|s)?|not (?:to be )?(?:distributed|redistributed|copied|shared|released)|(?:distribution|redistribution|copying|sharing) (?:is )?(?:restricted|not allowed|not permitted|not authorized)|private use only|(?:do not|don\x27t) (?:copy|share|upload|publish)|(?:without|requires?) (?:prior |written |explicit )?(?:consent|authorization))\b|согласие автора|запрещено|запрет`)

func itGrantLicense(text string) string {
	fields := strings.Fields(text)
	if len(fields) < 2 {
		return ""
	}
	m := ccWorkURL.FindStringSubmatch(fields[len(fields)-1])
	if m == nil {
		return ""
	}
	names := map[string]string{"by": "attribution", "by-sa": "attribution-sharealike", "by-nc": "attribution-noncommercial", "by-nc-sa": "attribution-noncommercial-sharealike"}
	label := strings.ToLower(strings.Join(fields[:len(fields)-1], " "))
	label = strings.ReplaceAll(label, "share alike", "sharealike")
	label = strings.TrimSuffix(label, ".")
	label = strings.TrimSuffix(label, " license")
	label = strings.TrimSuffix(label, " international")
	label = strings.TrimSuffix(label, " unported")
	if label != "creative commons "+names[m[1]]+" "+m[2] {
		return ""
	}
	return "CC-" + strings.ToUpper(m[1]) + "-" + m[2]
}

func parseITWorkGrant(message, title string) (license, author, statement string) {
	// Only accept an intact UTF-8 message; non-text and internal NUL
	// can hide a conflicting restriction. No fuzzy or truncated matching.
	if !utf8.ValidString(message) || len(message) > 8192 {
		return
	}
	for _, c := range message {
		if unicode.IsControl(c) && c != '\r' && c != '\n' && c != '\t' {
			return "", "", ""
		}
	}
	message = strings.ReplaceAll(strings.ReplaceAll(message, "\r\n", "\n"), "\r", "\n")
	var other []string
	for _, block := range itBlankParagraph.Split(message, -1) {
		block = strings.TrimSpace(block)
		flat := strings.Join(strings.Fields(block), " ")
		var a, tail string
		if m := itWorkCopyright.FindStringSubmatch(flat); m != nil {
			a, tail = m[1], m[2]
		} else {
			lines := strings.Split(block, "\n")
			if len(lines) >= 4 && title != "" && rightsKey(lines[0]) == rightsKey(title) {
				by := itWorkBy.FindStringSubmatch(strings.TrimSpace(lines[1]))
				lic := itWorkLicense.FindStringSubmatch(strings.Join(strings.Fields(strings.Join(lines[2:], " ")), " "))
				if by != nil && lic != nil {
					a, tail = by[1], lic[1]
				}
			}
		}
		l := itGrantLicense(tail)
		if l == "" {
			other = append(other, block)
			continue
		}
		if license != "" || strings.TrimSpace(a) == "" || retroRightsWords.MatchString(a) || extraRightsWords.MatchString(a) {
			return "", "", ""
		}
		license, author, statement = l, strings.TrimSpace(a), block
	}
	rest := strings.Join(other, "\n")
	// Other licensing language may scope or contradict this grant. Do not
	// discard it just because the declaration itself looks unambiguous.
	if retroRightsWords.MatchString(rest) || extraRightsWords.MatchString(rest) || detectLicense(rest) != "" {
		return "", "", ""
	}
	if license == "" {
		return "", "", ""
	}
	return
}

func readITWorkGrant(t Track, r io.ReaderAt) *licenseCandidate {
	if t.Format != "it" && t.Format != "mptm" {
		return nil
	}
	var h [192]byte
	if _, e := r.ReadAt(h[:], 0); e != nil || string(h[:4]) != "IMPM" || binary.LittleEndian.Uint16(h[46:48])&1 == 0 {
		return nil
	}
	n, off := int64(binary.LittleEndian.Uint16(h[54:56])), int64(binary.LittleEndian.Uint32(h[56:60]))
	tableEnd := int64(192) + int64(binary.LittleEndian.Uint16(h[32:34])) + 4*(int64(binary.LittleEndian.Uint16(h[34:36]))+int64(binary.LittleEndian.Uint16(h[36:38]))+int64(binary.LittleEndian.Uint16(h[38:40])))
	if n <= 0 || n > 8192 || off < tableEnd || off > t.Size || n > t.Size-off {
		return nil
	}
	b := make([]byte, int(n))
	if _, e := r.ReadAt(b, off); e != nil {
		return nil
	}
	b = bytes.TrimRight(b, "\x00")
	l, a, s := parseITWorkGrant(string(b), legacyTag(h[4:30]))
	if l == "" || len([]rune(s)) > 1000 {
		return nil
	}
	return &licenseCandidate{License: l, Source: t.Source + "/" + t.Path + " [тег IT song message]", Text: s, DeclaredAuthor: a}
}

func validITWorkGrant(t Track, h licenseCandidate) bool {
	if (t.Format != "it" && t.Format != "mptm") || h.Source != t.Source+"/"+t.Path+" [тег IT song message]" || h.DeclaredAuthor == "" || !validLicense(h.License) {
		return false
	}
	// Revalidation of the whole message happens when candidates are read
	// again from the same SHA-256 file immediately before saving rights.
	if t.Author != "" && rightsKey(t.Author) != rightsKey(h.DeclaredAuthor) {
		return false
	}
	return strings.HasPrefix(h.License, "CC-BY-")
}

func hasITWorkDeclaration(t Track, hints []licenseCandidate) bool {
	for _, h := range hints {
		if validITWorkGrant(t, h) {
			return true
		}
	}
	return false
}
