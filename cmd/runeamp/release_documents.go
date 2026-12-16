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

// Keep imported release documentation separate from playable files.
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

// Limit retained documents independently of the global expanded-byte budget.
// A full documentation directory must not prevent importing the music itself.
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
