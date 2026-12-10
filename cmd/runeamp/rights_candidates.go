package main

import (
	"io"
	"net/http"
	"path"
	"strings"
)

// These are unverified hints, not grants. A collection's LICENSE may cover
// software rather than music, or a track may contain separately licensed samples.
type licenseCandidate struct {
	License string `json:"license"`
	Source  string `json:"source"`
	Text    string `json:"text"`
}

func detectLicense(text string) string {
	s := strings.ToLower(text)
	// Longest identifiers first, to avoid misclassifying BY-NC-SA as BY.
	for _, v := range []struct{ id, url string }{
		{"CC-BY-NC-SA-4.0", "by-nc-sa"}, {"CC-BY-NC-4.0", "by-nc"}, {"CC-BY-SA-4.0", "by-sa"}, {"CC-BY-4.0", "by"},
	} {
		if strings.Contains(s, strings.ToLower(v.id)) || strings.Contains(s, "creativecommons.org/licenses/"+v.url+"/4.0") {
			return v.id
		}
	}
	if strings.Contains(s, "cc0-1.0") || strings.Contains(s, "creativecommons.org/publicdomain/zero/1.0") {
		return "CC0-1.0"
	}
	return ""
}
func (a *App) rightsCandidates(w http.ResponseWriter, r *http.Request) {
	var ids []string
	if !readQuery(w, r, &ids, 1<<20) {
		return
	}
	if len(ids) > 100 {
		fail(w, 400, "Максимум 100 треков для поиска")
		return
	}
	out := map[string][]licenseCandidate{}
	// Reuse directory evidence across tracks in one batch.
	cache := map[string]*licenseCandidate{}
	for _, id := range ids {
		a.mu.RLock()
		t, ok := a.lookupTrackLocked(id)
		a.mu.RUnlock()
		if !ok {
			continue
		}
		out[id] = []licenseCandidate{}
		dir := path.Dir(t.Path)
		stem := strings.TrimSuffix(t.Path, path.Ext(t.Path))
		paths := []string{t.Path + ".license", stem + ".license", stem + ".nfo", path.Join(dir, "LICENSE"), path.Join(dir, "LICENSE.txt"), path.Join(dir, "COPYING"), path.Join(dir, "COPYING.txt"), path.Join(dir, "license.txt")}
		seen := map[string]bool{}
		for _, p := range paths {
			if seen[p] {
				continue
			}
			seen[p] = true
			key := t.Source + "\x00" + p
			if _, exists := cache[key]; !exists {
				cache[key] = nil
				f, e := a.roots[t.Source].Open(p)
				if e != nil {
					continue
				}
				st, e := f.Stat()
				if e != nil || !st.Mode().IsRegular() || st.Size() > 65536 {
					f.Close()
					continue
				}
				b, e := io.ReadAll(io.LimitReader(f, 65536))
				f.Close()
				if e != nil {
					continue
				}
				text := string(b)
				license := detectLicense(text)
				if license == "" {
					continue
				}
				if len([]rune(text)) > 1000 {
					text = string([]rune(text)[:1000])
				}
				cache[key] = &licenseCandidate{License: license, Source: t.Source + "/" + p, Text: text}
			}
			if c := cache[key]; c != nil {
				out[id] = append(out[id], *c)
			}
		}
	}
	respond(w, out)
}
