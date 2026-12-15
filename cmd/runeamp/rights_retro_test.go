package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"
)

func retroFixture(format string) []byte {
	const notice = "SPDX-License-Identifier: CC-BY-NC-SA-3.0"
	switch format {
	case "mod":
		b := make([]byte, 1084+1024)
		copy(b, "Song")
		copy(b[1080:], "M.K.")
		copy(b[20:], "License:")
		copy(b[50:], "CC-BY-NC-SA-3.0")
		b[950] = 1
		return b
	case "it", "mptm":
		b := make([]byte, 400)
		copy(b, "IMPM")
		copy(b[4:], "Song")
		binary.LittleEndian.PutUint16(b[46:], 1)
		binary.LittleEndian.PutUint16(b[54:], uint16(len(notice)))
		binary.LittleEndian.PutUint32(b[56:], 200)
		copy(b[200:], notice)
		return b
	case "s3m":
		b := make([]byte, 240)
		copy(b, "Song")
		b[29] = 16
		copy(b[44:], "SCRM")
		binary.LittleEndian.PutUint16(b[34:], 1)
		binary.LittleEndian.PutUint16(b[96:], 8)
		copy(b[128+76:], "SCRS")
		copy(b[128+48:], "CC-BY-NC-SA-3.0")
		return b
	case "xm":
		b := make([]byte, 336+33+40+8+len(notice))
		copy(b, "Extended Module: ")
		b[37] = 0x1a
		binary.LittleEndian.PutUint16(b[58:], 0x104)
		binary.LittleEndian.PutUint32(b[60:], 276)
		binary.LittleEndian.PutUint16(b[72:], 1)
		binary.LittleEndian.PutUint32(b[336:], 33)
		copy(b[340:], "License")
		binary.LittleEndian.PutUint16(b[363:], 1)
		binary.LittleEndian.PutUint32(b[365:], 40)
		copy(b[369+18:], "CC-BY-NC-SA-3.0")
		off := 409
		copy(b[off:], "text")
		binary.LittleEndian.PutUint32(b[off+4:], uint32(len(notice)))
		copy(b[off+8:], notice)
		return b
	case "pt3", "ts":
		b := make([]byte, 203)
		copy(b, "ProTracker 3.")
		copy(b[30:], "CC-BY-NC-SA-3.0")
		copy(b[62:], " by ")
		copy(b[66:], "Test author")
		return b
	case "sid":
		b := make([]byte, 130)
		copy(b, "PSID")
		binary.BigEndian.PutUint16(b[4:], 2)
		binary.BigEndian.PutUint16(b[6:], 124)
		copy(b[86:], "CC-BY-NC-SA-3.0")
		return b
	case "ay":
		b := make([]byte, 100)
		copy(b, "ZXAYEMUL")
		binary.BigEndian.PutUint16(b[14:], 6)
		copy(b[20:], notice)
		return b
	case "ym":
		b := make([]byte, 34)
		copy(b, "YM6!LeOnArD!")
		binary.BigEndian.PutUint16(b[20:], 1)
		// One digidrum must be skipped, not interpreted as a text tag.
		b = append(b, 0, 0, 0, 4, 0xff, 0xff, 0xff, 0xff)
		return append(b, []byte("Song\x00Author\x00"+notice+"\x00")...)
	case "vtx":
		b := make([]byte, 16)
		copy(b, "ay")
		return append(b, []byte("Song\x00Author\x00Source\x00Tracker\x00"+notice+"\x00")...)
	}
	return nil
}
func TestRetroLicenseFields(t *testing.T) {
	for _, format := range []string{"mod", "xm", "s3m", "it", "mptm", "pt3", "ts", "sid", "ay", "ym", "vtx"} {
		t.Run(format, func(t *testing.T) {
			b := retroFixture(format)
			tr := Track{Path: "fixture." + format, Source: "music", Format: format, Size: int64(len(b))}
			hints := embeddedRightsCandidates(tr, bytes.NewReader(b))
			if len(hints) == 0 {
				t.Fatal("license missing")
			}
			for _, h := range hints {
				if h.License != "CC-BY-NC-SA-3.0" || !strings.Contains(h.Source, "[тег ") {
					t.Fatal(h)
				}
			}
			if _, ok := automaticRight(tr, hints, nil); ok {
				t.Fatal("tracker comments alone must not grant rights")
			}
			// Exercise every truncated prefix, including corrupt pointer tables.
			for n := 0; n < len(b); n++ {
				tr.Size = int64(n)
				_ = embeddedRightsCandidates(tr, bytes.NewReader(b[:n]))
			}
		})
	}
}
func TestRetroRightsNoFalseGrant(t *testing.T) {
	for _, x := range []struct{ text, want string }{
		{"1994 Some Music Group", ""}, {"(C) 1997 Author", ""}, {"free to distribute, not for commercial use", "unknown"}, {"Creative Commons Attribution-NoDerivatives 4.0", "unknown"}, {"CC-BY-ND-4.0", "unknown"}, {"CC0-1.0; all rights reserved", "reserved"}, {"CC0-1.0 / CC-BY-4.0", "unknown"},
	} {
		if got := retroLicenseHint(x.text); got != x.want {
			t.Fatal(x.text, got, x.want)
		}
	}
	b := retroFixture("mod")
	for i := 20; i < 950; i++ {
		b[i] = 0
	}
	copy(b[1100:], "CC0-1.0") // pattern/sample bytes, not metadata
	tr := Track{Format: "mod", Path: "x.mod", Size: int64(len(b))}
	if got := embeddedRightsCandidates(tr, bytes.NewReader(b)); len(got) != 0 {
		t.Fatal("sample data misread as license", got)
	}
}
func TestRightsSearchFormatScopes(t *testing.T) {
	a := setup(t)
	a.db.SetMaxOpenConns(1)
	for _, init := range []func() error{a.initRights, a.initRightsSearch} {
		if e := init(); e != nil {
			t.Fatal(e)
		}
	}
	for i, format := range []string{"mod", "xm", "it", "s3m", "pt3", "ay", "sid", "ym", "mp3", "ogg"} {
		id := fmt.Sprintf("%032x", i)
		a.tracks[id] = Track{ID: id, Format: format}
	}
	for _, x := range []struct {
		scope string
		count int
	}{{"retro", 8}, {"tracker", 4}, {"chiptune", 4}, {"audio", 2}, {"all", 10}} {
		if e := a.prepareRightsSearchScope(x.scope); e != nil {
			t.Fatal(e)
		}
		if s, e := a.searchState(); e != nil || s.Total != x.count || s.Scope != x.scope {
			t.Fatal(s, e)
		}
	}
	if e := a.prepareRightsSearchScope("wrong"); e == nil {
		t.Fatal("accepted invalid scope")
	}
}

func TestRetroWorkerUsesModuleMetadata(t *testing.T) {
	t.Setenv("RUNEAMP_MODARCHIVE_API_KEY", "")
	a := setup(t)
	a.db.SetMaxOpenConns(1)
	for _, init := range []func() error{a.initRights, a.initRightsSearch} {
		if e := init(); e != nil {
			t.Fatal(e)
		}
	}
	for name, b := range map[string][]byte{"notice.it": retroFixture("it"), "known.pt3": []byte("module"), "known.pt3.license": []byte("SPDX-License-Identifier: CC0-1.0"), "ignored.mp3": []byte("audio"), "ignored.mp3.license": []byte("SPDX-License-Identifier: CC0-1.0")} {
		if e := a.roots["music"].WriteFile(name, b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e := a.scan(); e != nil {
		t.Fatal(e)
	}
	if e := a.prepareRightsSearchScope("retro"); e != nil {
		t.Fatal(e)
	}
	if e := a.runRightsSearch(context.Background()); e != nil {
		t.Fatal(e)
	}
	s, e := a.searchState()
	if e != nil || s.Total != 2 || s.Applied != 1 || s.Review != 1 || s.Pending != 0 {
		t.Fatal(s, e)
	}
	var result string
	if e := a.db.QueryRow("SELECT result FROM rights_search_results WHERE track_id=?", trackID("music", "notice.it")).Scan(&result); e != nil || !strings.Contains(result, "IT song message") {
		t.Fatal(result, e)
	}
	c, e := a.publicationCatalog()
	if e != nil {
		t.Fatal(e)
	}
	if r := c.right(trackID("music", "known.pt3")); r.License != "CC0-1.0" || r.Visibility != "private" {
		t.Fatal(r)
	}
	if r := c.right(trackID("music", "ignored.mp3")); r.License != "unknown" {
		t.Fatal("audio included in retro queue", r)
	}
}
