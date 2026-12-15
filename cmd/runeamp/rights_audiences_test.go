package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAudienceRightsMigration(t *testing.T) {
	for _, policy := range []string{"private", "licensed", "noncommercial", "manual", "unverified"} {
		t.Run(policy, func(t *testing.T) {
			a := setup(t)
			a.db.SetMaxOpenConns(1)
			if _, e := a.db.Exec("CREATE TABLE publication_policy(id INTEGER PRIMARY KEY,policy TEXT NOT NULL)"); e != nil {
				t.Fatal(e)
			}
			if _, e := a.db.Exec("INSERT INTO publication_policy VALUES(1,?)", policy); e != nil {
				t.Fatal(e)
			}
			if e := a.initRights(); e != nil {
				t.Fatal(e)
			}
			c, e := a.publicationCatalog()
			if e != nil {
				t.Fatal(e)
			}
			want, _ := json.Marshal(presetAudience(policy))
			for _, role := range []string{"guest", "listener"} {
				got, _ := json.Marshal(c.audience(role))
				if string(got) != string(want) {
					t.Fatal(role, string(got), string(want))
				}
			}
		})
	}
}

func TestAudienceFolderInheritance(t *testing.T) {
	a := setup(t)
	a.db.SetMaxOpenConns(1)
	if e := a.initRights(); e != nil {
		t.Fatal(e)
	}
	root := a.roots["music"]
	for _, dir := range []string{"album", "album/sub", "other"} {
		if e := root.Mkdir(dir, 0700); e != nil {
			t.Fatal(e)
		}
	}
	for i, p := range []string{"album/song.mp3", "album/sub/nested.mp3", "other/free.mp3"} {
		if e := root.WriteFile(p, []byte(fmt.Sprintf("test song %d", i)), 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e := a.scan(); e != nil {
		t.Fatal(e)
	}
	policy := `{"guest":{"licenses":["CC0-1.0"]},"listener":{"licenses":["CC0-1.0","CC-BY-NC"]}}`
	w := httptest.NewRecorder()
	a.rightsPolicy(w, httptest.NewRequest("PUT", "/policy", strings.NewReader(policy)))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	folder := func(p, vis string, recursive bool) folderRightsView {
		b, _ := json.Marshal(folderRight{Source: "music", Path: p, Visibility: vis, Recursive: recursive})
		w := httptest.NewRecorder()
		a.folderRights(w, httptest.NewRequest("PUT", "/folder", strings.NewReader(string(b))))
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		var v folderRightsView
		if e := json.Unmarshal(w.Body.Bytes(), &v); e != nil {
			t.Fatal(e)
		}
		return v
	}
	edit := func(p, lic, vis string) {
		id := trackID("music", p)
		b, _ := json.Marshal(map[string]any{"ids": []string{id}, "license": lic, "visibility": vis, "credit": "Test author", "evidence": "Test license"})
		w := httptest.NewRecorder()
		a.rightsEdit(w, httptest.NewRequest("PATCH", "/rights", strings.NewReader(string(b))))
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	edit("album/song.mp3", "CC0-1.0", "inherit")
	edit("album/sub/nested.mp3", "CC-BY-NC-4.0", "public")
	edit("other/free.mp3", "CC0-1.0", "inherit")
	v := folder("album", "registered", true)
	if v.Total != 2 || v.Guests != 0 || v.Listeners != 2 {
		t.Fatal(v)
	}
	folder("album/sub", "public", true)
	check := func(role string, n int) {
		ts, e := a.filterRightsRole(a.trackSnapshot(), role)
		if e != nil || len(ts) != n {
			t.Fatal(role, len(ts), n, e)
		}
	}
	check("guest", 1)
	check("listener", 3)
	check("admin", 3)
	folder("album", "private", true)
	check("guest", 1)
	check("listener", 1)
	folder("album", "registered", false)
	check("guest", 1)
	check("listener", 3)
	if e := root.WriteFile("album/sub/new.mp3", []byte("new"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := a.scan(); e != nil {
		t.Fatal(e)
	}
	edit("album/sub/new.mp3", "CC0-1.0", "inherit")
	check("guest", 2)
	check("listener", 4)
	folder("album", "registered", true)
	check("guest", 1)
	check("listener", 4)
	edit("album/sub/new.mp3", "CC0-1.0", "private")
	check("listener", 3)
	if e := a.initRights(); e != nil {
		t.Fatal(e)
	}
	check("guest", 1)
	check("listener", 3)
}
