package main

import (
	"io"
	"strings"
	"unicode"
	"unicode/utf8"
)

type embeddedLicenseTag struct{ Key, Value string }

func collectEmbeddedLicense(out *[]embeddedLicenseTag, key, value string) {
	key = strings.ToUpper(strings.TrimSpace(key))
	switch key {
	case "LICENSE", "LICENSEURL", "LICENSE_URL", "LICENSE URL", "LICENSE-URL", "COPYRIGHT", "COPYRIGHTURL", "COPYRIGHT_URL", "TCOP", "WCOP", "SPDX-LICENSE-IDENTIFIER":
	default:
		return
	}
	if len(value) > 8192 || !utf8.ValidString(value) || len(*out) >= 32 {
		return
	}
	// Multiple text values must be evaluated together, not silently truncated
	// at a NUL delimiter. Control characters other than whitespace are rejected.
	value = strings.TrimSpace(strings.ReplaceAll(value, "\x00", "\n"))
	for _, r := range value {
		if unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' {
			return
		}
	}
	if value != "" {
		*out = append(*out, embeddedLicenseTag{key, value})
	}
}

func embeddedRightsCandidates(t Track, r io.ReaderAt) []licenseCandidate {
	var tags []embeddedLicenseTag
	m := Metadata{licenseTags: &tags}
	switch t.Format {
	case "mp3", "aac":
		extractID3(r, t.Size, &m)
	case "flac":
		extractFLAC(r, t.Size, &m)
	case "ogg", "opus":
		extractOgg(r, t.Size, &m)
	case "m4a":
		extractMP4(r, t.Size, &m)
	case "wav":
		extractRIFF(r, t.Size, &m)
	default:
		tags = retroRightsTags(t, r)
	}
	out := []licenseCandidate{}
	grant := readITWorkGrant(t, r)
	seen := map[string]bool{}
	for _, tag := range tags {
		license := detectLicense(tag.Value)
		if formatInfo(t.Format).Family != "audio" {
			license = retroLicenseHint(tag.Value)
			if license == "" {
				continue
			}
		}
		lower := strings.ToLower(tag.Value)
		if strings.Contains(lower, "all rights reserved") || strings.Contains(lower, "все права защищены") {
			license = "reserved"
		}
		if license == "" {
			if tag.Key == "COPYRIGHT" || tag.Key == "TCOP" {
				continue
			}
			license = "unknown"
		}
		// Evaluate the complete validated message before shortening the UI text.
		if grant != nil && tag.Key == "IT song message" {
			out = append(out, *grant)
			continue
		}
		text := tag.Value
		if len([]rune(text)) > 1000 {
			text = string([]rune(text)[:1000])
		}
		key := tag.Key + "\x00" + text
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, licenseCandidate{License: license, Source: t.Source + "/" + t.Path + " [тег " + tag.Key + "]", Text: text})
	}
	return out
}
