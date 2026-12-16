package main

import (
	"io"
	"os"
	"path"
	"strings"
)

const releaseDocumentDir = ".runeamp-release"
const maxReleaseDocument = 65536
const maxReleaseDocumentsPerDir = 64

// Archive documentation is untrusted. Never materialize an imported .license
// beside a track where the administrator's explicit sidecar rule applies.
func releaseDocument(name string) bool {
	name = strings.ToLower(path.Base(name))
	switch path.Ext(name) {
	case ".txt", ".md", ".nfo", ".diz", ".license":
		return true
	}
	switch name {
	case "license", "copying", "readme", "readme.1st", "credits":
		return true
	}
	return false
}
func releaseDocumentTarget(target string) string {
	return path.Join(path.Dir(target), releaseDocumentDir, path.Base(target))
}

type rightsLocalCache struct {
	files        map[string]*licenseCandidate
	releases     map[string][]licenseCandidate
	releaseCount int
}

func newRightsLocalCache() *rightsLocalCache {
	return &rightsLocalCache{files: map[string]*licenseCandidate{}, releases: map[string][]licenseCandidate{}}
}
func (a *App) importedReleaseCandidates(t Track, dir string, cache *rightsLocalCache) []licenseCandidate {
	folder := path.Join(dir, releaseDocumentDir)
	key := t.Source + "\x00" + folder
	if v, ok := cache.releases[key]; ok {
		return v
	}
	cache.releases[key] = nil
	root := a.roots[t.Source]
	st, e := root.Lstat(folder)
	if e != nil || !st.IsDir() {
		return nil
	}
	f, e := root.Open(folder)
	if e != nil {
		return nil
	}
	entries, e := f.ReadDir(maxReleaseDocumentsPerDir + 1)
	f.Close()
	if e != nil && e != io.EOF {
		return nil
	}
	var out []licenseCandidate
	if len(entries) > maxReleaseDocumentsPerDir {
		out = append(out, licenseCandidate{License: "unknown", Source: t.Source + "/" + folder, Text: "Слишком много документов релиза; требуется проверка полной папки"})
		entries = entries[:maxReleaseDocumentsPerDir]
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !releaseDocument(entry.Name()) {
			continue
		}
		info, e := entry.Info()
		if e != nil || info.Size() > maxReleaseDocument {
			continue
		}
		p := path.Join(folder, entry.Name())
		file, e := root.Open(p)
		if e != nil {
			continue
		}
		b, e := io.ReadAll(io.LimitReader(file, maxReleaseDocument+1))
		file.Close()
		if e != nil || len(b) > maxReleaseDocument || strings.ContainsRune(string(b), 0) {
			continue
		}
		text := string(b)
		license := retroLicenseHint(text)
		if license == "" {
			continue
		}
		out = append(out, licenseCandidate{License: license, Source: t.Source + "/" + p, Text: trimRightsText(text, 1000)})
	}
	cache.releases[key] = out
	cache.releaseCount += len(out)
	return out
}

// Limit retained documents independently of the global expanded-byte budget.
// A full evidence directory must not prevent importing the music itself.
func (z *zipImport) releaseDocumentRoom(target string) (bool, error) {
	dir := path.Dir(target)
	st, e := z.root.Lstat(dir)
	if os.IsNotExist(e) {
		return true, nil
	}
	if e != nil {
		return false, e
	}
	if !st.IsDir() {
		return false, nil
	}
	f, e := z.root.Open(dir)
	if e != nil {
		return false, e
	}
	entries, e := f.ReadDir(maxReleaseDocumentsPerDir)
	f.Close()
	if e != nil && e != io.EOF {
		return false, e
	}
	return len(entries) < maxReleaseDocumentsPerDir, nil
}
