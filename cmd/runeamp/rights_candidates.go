package main

import (
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
)

// These are unverified hints, not grants. A collection's LICENSE may cover
// software rather than music, or a track may contain separately licensed samples.
type licenseCandidate struct {
	License        string `json:"license"`
	Source         string `json:"source"`
	Text           string `json:"text"`
	DeclaredAuthor string `json:"declaredAuthor,omitempty"`
}

var ccURLPattern = regexp.MustCompile(`(?i)https?://creativecommons\.org/[^\s<>"']+`)
var ccIDPattern = regexp.MustCompile(`(?i)\b(?:CC0-1\.0|CC-BY(?:-NC-SA|-NC|-SA)?-(?:1\.0|2\.0|2\.5|3\.0|4\.0))\b`)

func detectLicense(text string) string {
	// Only generic license URLs; jurisdiction ports require explicit review.
	licenses := map[string]bool{}
	for _, raw := range ccURLPattern.FindAllString(text, -1) {
		u, e := url.Parse(strings.TrimRight(raw, ".,);]"))
		if e != nil || !strings.EqualFold(u.Host, "creativecommons.org") {
			continue
		}
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(parts) == 3 && parts[0] == "publicdomain" && parts[1] == "zero" && parts[2] == "1.0" {
			licenses["CC0-1.0"] = true
			continue
		}
		if len(parts) < 3 || parts[0] != "licenses" {
			continue
		}
		if len(parts) > 3 && parts[3] != "legalcode" && parts[3] != "deed.en" && parts[3] != "deed.ru" {
			return ""
		}
		if len(parts) > 4 {
			return ""
		}
		v := "CC-" + strings.ToUpper(parts[1]) + "-" + parts[2]
		if validLicense(v) {
			licenses[v] = true
		}
	}
	for _, at := range ccIDPattern.FindAllStringIndex(text, -1) {
		if at[1] < len(text) && (text[at[1]] == '-' || text[at[1]] == '.' && at[1]+1 < len(text) && text[at[1]+1] >= '0' && text[at[1]+1] <= '9') {
			continue
		}
		licenses[strings.ToUpper(text[at[0]:at[1]])] = true
	}
	if len(licenses) == 1 {
		for v := range licenses {
			return v
		}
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
	cache := newRightsLocalCache()
	for _, id := range ids {
		a.mu.RLock()
		t, ok := a.lookupTrackLocked(id)
		a.mu.RUnlock()
		if !ok {
			continue
		}
		out[id] = a.localRightsCandidates(t, cache)
	}
	respond(w, out)
}

func (a *App) localRightsCandidates(t Track, cache *rightsLocalCache) []licenseCandidate {
	out := []licenseCandidate{}
	dir := path.Dir(t.Path)
	stem := strings.TrimSuffix(t.Path, path.Ext(t.Path))
	paths := []string{t.Path + ".license", stem + ".license", stem + ".nfo", stem + ".txt"}
	// Release documentation often lives beside a module or one folder above
	// it. Keep ancestor search bounded, and treat these texts as candidates.
	for i := 0; i < 3; i++ {
		out = append(out, a.importedReleaseCandidates(t, dir, cache)...)
		for _, name := range []string{"LICENSE", "LICENSE.txt", "COPYING", "COPYING.txt", "license.txt", "README", "README.txt", "README.TXT", "README.md", "readme.txt", "FILE_ID.DIZ", "file_id.diz", "RELEASE.NFO", "release.nfo", "readme.1st"} {
			paths = append(paths, path.Join(dir, name))
		}
		if dir == "." || dir == "/" {
			break
		}
		dir = path.Dir(dir)
	}
	seen := map[string]bool{}
	for _, p := range paths {
		if seen[p] {
			continue
		}
		seen[p] = true
		key := t.Source + "\x00" + p
		if _, exists := cache.files[key]; !exists {
			cache.files[key] = nil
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
			if formatInfo(t.Format).Family != "audio" {
				license = retroLicenseHint(text)
			}
			if license == "" {
				continue
			}
			if len([]rune(text)) > 1000 {
				text = string([]rune(text)[:1000])
			}
			cache.files[key] = &licenseCandidate{License: license, Source: t.Source + "/" + p, Text: text}
		}
		if c := cache.files[key]; c != nil {
			out = append(out, *c)
		}
	}
	// Use the same rooted file validation as playback. Embedded metadata is
	// per-file evidence and never enters the directory cache.
	switch formatInfo(t.Format).Family {
	case "tracker", "chiptune", "audio":
		if _, f, e := a.get(t.ID); e == nil {
			out = append(out, embeddedRightsCandidates(t, f)...)
			f.Close()
		}
	}
	return out
}
