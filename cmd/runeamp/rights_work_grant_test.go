package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

func itMessageFixture(title, message string) []byte {
	b := make([]byte, 200+len(message)+1)
	copy(b, "IMPM")
	copy(b[4:30], title)
	binary.LittleEndian.PutUint16(b[46:], 1)
	binary.LittleEndian.PutUint16(b[54:], uint16(len(message)+1))
	binary.LittleEndian.PutUint32(b[56:], 200)
	copy(b[200:], message)
	return b
}
func TestITWorkDeclaration(t *testing.T) {
	const body = "This work is (c) 2023 by Example Artist and is licensed under a\nCreative Commons Attribution-Noncommercial-Share Alike 3.0 License.\nhttps://creativecommons.org/licenses/by-nc-sa/3.0/"
	const prefix = "Music for the party.\n\n"
	for _, tc := range []struct {
		name, message string
		ok            bool
	}{
		{"whole-work", prefix + body, true},
		{"long-message", strings.Repeat("Greetings to everyone. ", 70) + "\n\n" + body, true},
		{"title-author", "Song\nby Example Artist\nlicensed under creative commons attribution-noncommercial-sharealike 3.0 international\nhttps://creativecommons.org/licenses/by-nc-sa/3.0/", true},
		{"sample-only", "Samples are licensed under Creative Commons Attribution-Noncommercial-Share Alike 3.0 License.\nhttps://creativecommons.org/licenses/by-nc-sa/3.0/", false},
		{"unrelated-url", "Thanks!\nhttps://creativecommons.org/licenses/by-nc-sa/3.0/", false},
		{"negated", strings.Replace(body, "is licensed", "is not licensed", 1), false},
		{"conflict", body + "\n\nAll rights reserved.", false},
		{"later-condition", body + "\n\nDo not redistribute.", false},
		{"personal-only", body + "\n\nPersonal use only.", false},
		{"prohibited", body + "\n\nRedistribution is prohibited.", false},
		{"forbidden", body + "\n\nCopying forbidden.", false},
		{"not-distributed", body + "\n\nThis is not to be distributed.", false},
		{"private-only", body + "\n\nPrivate use only.", false},
		{"russian-restriction", body + "\n\nРаспространение запрещено.", false},
		{"do-not-share", body + "\n\nDo not share this song.", false},
		{"wrong-title", "Other song\nby Example Artist\nlicensed under creative commons attribution-noncommercial-sharealike 3.0 international\nhttps://creativecommons.org/licenses/by-nc-sa/3.0/", false},
		{"wrong-version", strings.Replace(body, "3.0 License", "4.0 License", 1), false},
		{"additional-license", body + "\n\nSPDX-License-Identifier: CC0-1.0", false},
		{"internal-nul", body + "\x00not licensed", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := itMessageFixture("Song", tc.message)
			tr := Track{Format: "it", Path: "song.it", Name: "song.it", Source: "music", Size: int64(len(b))}
			hints := embeddedRightsCandidates(tr, bytes.NewReader(b))
			v, ok := automaticRight(tr, hints, nil)
			if ok != tc.ok {
				t.Fatal(v, ok, hints)
			}
			if ok && (v.License != "CC-BY-NC-SA-3.0" || v.Visibility != "private" || !strings.Contains(v.Credit, "Example Artist")) {
				t.Fatal(v)
			}
			if ok {
				tr.Author = "Different Artist"
				if _, ok := automaticRight(tr, hints, nil); ok {
					t.Fatal("conflicting attribution accepted")
				}
			}
		})
	}
}
func TestITWorkDeclarationRealModules(t *testing.T) {
	dir := os.Getenv("RUNEAMP_TEST_IT_LICENSE_FIXTURES")
	if dir == "" {
		t.Skip("optional genuine modules")
	}
	a := providerApp(t)
	names := map[string]string{"215029.it": "CC-BY-NC-SA-4.0", "210408.it": "CC-BY-NC-SA-3.0", "192017.it": "unknown"}
	for name := range names {
		b, e := os.ReadFile(filepath.Join(dir, name))
		if e != nil {
			t.Fatal(e)
		}
		if e = a.roots["music"].WriteFile(name, b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e := a.scan(); e != nil {
		t.Fatal(e)
	}
	if e := a.prepareRightsSearchMode("retro", true, true); e != nil {
		t.Fatal(e)
	}
	if e := a.runRightsSearchWithPlan(context.Background(), &rightsLookupPlan{app: a}); e != nil {
		t.Fatal(e)
	}
	catalog, e := a.publicationCatalog()
	if e != nil {
		t.Fatal(e)
	}
	for name, want := range names {
		id := trackID("music", name)
		right := catalog.right(id)
		t.Logf("%s => %s, credit %s", name, right.License, right.Credit)
		if right.License != want {
			t.Errorf("%s: got %s want %s", name, right.License, want)
		}
		if want != "unknown" && (right.Visibility != "private" || right.Hash == "" || right.Credit == "") {
			t.Fatal("missing private hash-bound evidence", right)
		}
	}
}

// Optional read-only audit: format-stratified, stable hash-ranked sample.
// No database or music files are changed.
func TestRightsLibraryEmbeddedSample(t *testing.T) {
	root := os.Getenv("RUNEAMP_TEST_RIGHTS_LIBRARY")
	if root == "" {
		t.Skip("optional user library audit")
	}
	type entry struct{ path, key string }
	entries := map[string][]entry{}
	formats := []string{"it", "xm", "s3m", "mod", "pt3", "pt2", "sid", "ym", "ay", "vtx"}
	allowed := map[string]bool{}
	for _, f := range formats {
		allowed[f] = true
	}
	if e := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), ".")
		if d.Type().IsRegular() && allowed[ext] {
			entries[ext] = append(entries[ext], entry{path, fmt.Sprintf("%x", sha256.Sum256([]byte(path)))})
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	limit := 25
	if raw := os.Getenv("RUNEAMP_TEST_RIGHTS_SAMPLE_LIMIT"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			t.Fatal("invalid RUNEAMP_TEST_RIGHTS_SAMPLE_LIMIT")
		}
		limit = n
	}
	total, examined, candidates, applied, denied := 0, 0, 0, 0, 0
	for _, format := range formats {
		list := entries[format]
		total += len(list)
		sort.Slice(list, func(i, j int) bool { return list[i].key < list[j].key })
		selected := list[:min(limit, len(list))]
		hits, grants, inaccessible := 0, 0, 0
		for _, e := range selected {
			f, err := os.Open(e.path)
			if os.IsPermission(err) {
				inaccessible++
				t.Logf("unreadable: %s", e.path)
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			st, err := f.Stat()
			if err != nil {
				f.Close()
				t.Fatal(err)
			}
			tr := Track{Source: "audit", Path: filepath.Base(e.path), Name: filepath.Base(e.path), Format: format, Size: st.Size()}
			hints := embeddedRightsCandidates(tr, f)
			f.Close()
			if len(hints) > 0 {
				hits++
			}
			if v, ok := automaticRight(tr, hints, nil); ok {
				grants++
				t.Logf("candidate %s — %s (%s)", tr.Name, v.License, v.Credit)
			}
			if len(hints) > 0 {
				for _, h := range hints {
					if h.License != "unknown" {
						t.Logf("manual lead %s: %s %s", tr.Name, h.License, h.Source)
					}
				}
			}
		}
		examined += len(selected) - inaccessible
		denied += inaccessible
		candidates += hits
		applied += grants
		t.Logf("%s: %d/%d examined, %d unreadable, %d with embedded rights language, %d work-level grants", format, len(selected)-inaccessible, len(list), inaccessible, hits, grants)
	}
	t.Logf("library sample: %d/%d files across selected formats, %d unreadable in sample, %d with rights language, %d recognized work-level declarations", examined, total, denied, candidates, applied)
}

func TestITWorkDeclarationOnlineConflict(t *testing.T) {
	for _, tc := range []struct{ name, license, status, want string }{
		{"different-version", "CC-BY-NC-SA-4.0", "candidate", "unknown"},
		{"same-version", "CC-BY-NC-SA-3.0", "candidate", "CC-BY-NC-SA-3.0"},
		{"unrelated-failure", "", "error", "CC-BY-NC-SA-3.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := providerApp(t)
			msg := "This work is (c) 2023 by Example Artist and is licensed under a\nCreative Commons Attribution-Noncommercial-Share Alike 3.0 License.\nhttps://creativecommons.org/licenses/by-nc-sa/3.0/"
			b := itMessageFixture("Song", msg)
			if e := a.roots["music"].WriteFile("song.it", b, 0600); e != nil {
				t.Fatal(e)
			}
			if e := a.scan(); e != nil {
				t.Fatal(e)
			}
			if e := a.prepareRightsSearchMode("retro", true, false); e != nil {
				t.Fatal(e)
			}
			calls := 0
			plan := &rightsLookupPlan{app: a, primary: []rightsProvider{{ID: "modarchive", Name: "Mod Archive", Lookup: func(ctx context.Context, in rightsLookup) []archiveHint {
				calls++
				return []archiveHint{{Provider: "Mod Archive", License: tc.license, Status: tc.status, Exact: tc.license != "", Author: "Example Artist", Source: "https://modarchive.org/index.php?query=42"}}
			}}}}
			if e := a.runRightsSearchWithPlan(context.Background(), plan); e != nil {
				t.Fatal(e)
			}
			c, e := a.publicationCatalog()
			if e != nil {
				t.Fatal(e)
			}
			v := c.right(trackID("music", "song.it"))
			if calls != 1 || v.License != tc.want {
				t.Fatal(calls, v, tc.want)
			}
		})
	}
}

func TestRetroRestrictionHint(t *testing.T) {
	for _, text := range []string{"Redistribution prohibited", "Copying forbidden", "Распространение запрещено", "Do not share"} {
		if got := retroLicenseHint(text); got != "unknown" {
			t.Errorf("%q: got %q; want manual review", text, got)
		}
	}
}
