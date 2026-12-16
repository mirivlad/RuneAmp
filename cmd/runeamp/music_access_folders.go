package main

import (
	"net/http"
	"path"
	"strings"
)

type folderAccessRule struct {
	Source     string `json:"source"`
	Path       string `json:"path"`
	Visibility string `json:"visibility"`
	Recursive  bool   `json:"recursive"`
}

func validVisibility(v string) bool {
	return v == "inherit" || v == "private" || v == "registered" || v == "public"
}
func (c accessCatalog) folderAccess(source, dir string) (visibility string, explicit bool) {
	visibility = "inherit"
	for p := dir; ; p = path.Dir(p) {
		if f, ok := c.folders[source+"\x00"+p]; ok && (p == dir || f.Recursive) {
			switch f.Visibility {
			case "private":
				return "private", false
			case "registered":
				visibility = "registered"
				explicit = true
			case "public":
				if visibility == "inherit" {
					visibility = "public"
				}
				explicit = true
			}
		}
		if p == "." || p == "/" {
			break
		}
	}
	return
}

type folderAccessView struct {
	Rule      folderAccessRule `json:"rule"`
	Effective string           `json:"effective"`
	Total     int              `json:"total"`
	Guests    int              `json:"guests"`
	Listeners int              `json:"listeners"`
}

func (a *App) folderAccessAPI(w http.ResponseWriter, r *http.Request) {
	f := folderAccessRule{Source: r.URL.Query().Get("source"), Path: r.URL.Query().Get("path"), Visibility: "inherit", Recursive: true}
	if r.Method == "PUT" {
		if !readQuery(w, r, &f, 8192) {
			return
		}
	}
	root, ok := a.roots[f.Source]
	if !ok || !safeDirectory(root, f.Path) || !validVisibility(f.Visibility) {
		fail(w, 400, "Некорректная папка или публичность")
		return
	}
	if r.Method == "PUT" {
		a.scanMu.Lock()
		if !safeDirectory(root, f.Path) {
			a.scanMu.Unlock()
			fail(w, 409, "Папка изменилась")
			return
		}
		var e error
		if f.Visibility == "inherit" {
			_, e = a.db.Exec("DELETE FROM publication_folders WHERE source=? AND path=?", f.Source, f.Path)
		} else {
			_, e = a.db.Exec("INSERT INTO publication_folders(source,path,visibility,recursive) VALUES(?,?,?,?) ON CONFLICT(source,path) DO UPDATE SET visibility=excluded.visibility,recursive=excluded.recursive", f.Source, f.Path, f.Visibility, f.Recursive)
		}
		a.scanMu.Unlock()
		if e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
	}
	c, e := a.accessCatalog()
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	if v, ok := c.folders[f.Source+"\x00"+f.Path]; ok {
		f = v
	} else {
		f.Visibility = "inherit"
		f.Recursive = true
	}
	effective, _ := c.folderAccess(f.Source, f.Path)
	if !musicAccessAllowed("listener", c.accessDefault, effective) {
		effective = "private"
	} else if !musicAccessAllowed("guest", c.accessDefault, effective) {
		effective = "registered"
	} else {
		effective = "public"
	}
	result := folderAccessView{Rule: f, Effective: effective}
	// Effective access from the indexed catalog.
	ts := a.trackSnapshot()
	for _, t := range ts {
		if t.Source != f.Source || !(f.Path == "." || strings.HasPrefix(t.Path, f.Path+"/")) {
			continue
		}
		result.Total++
		guest, listener := a.trackAudienceFlags(c, t)
		if guest {
			result.Guests++
		}
		if listener {
			result.Listeners++
		}
	}
	respond(w, result)
}
