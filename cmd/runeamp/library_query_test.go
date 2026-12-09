package main

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSelectiveLibraryQueries(t *testing.T) {
	a := setup(t)
	for _, x := range []struct {
		source, path, format, author, title, chip string
		songs                                     int
	}{
		{"music", "root.pt3", "pt3", "Composer", "Root", "", 0},
		{"music", "ZX/Pack/a.pt3", "pt3", "Composer", "Alpha", "AY/YM", 0},
		{"music", "ZX/Pack/sub/b.ts", "ts", "Other", "Beta", "AY/YM", 0},
		{"music", "ZX/Pack2/c.sid", "sid", "Composer", "Gamma", "MOS8580", 3},
		{"uploads", "ZX/Pack/d.ym", "ym", "Other", "Delta", "", 0},
	} {
		tr, _ := makeTrack(x.source, x.path, 100)
		tr.Author = x.author
		tr.Title = x.title
		tr.Chip = x.chip
		tr.Songs = x.songs
		if x.songs > 0 {
			tr.DefaultSong = 2
			tr.Song = 2
		}
		a.tracks[tr.ID] = tr
	}
	req := func(body string) []Track {
		t.Helper()
		w := httptest.NewRecorder()
		a.queryLibrary(w, httptest.NewRequest("POST", "/api/library/query", strings.NewReader(body)))
		var ts []Track
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &ts) != nil {
			t.Fatal(w.Code, w.Body.String())
		}
		return ts
	}
	if ts := req(`{"folder":"","recursive":false}`); len(ts) != 1 || ts[0].Name != "root.pt3" {
		t.Fatal(ts)
	}
	if ts := req(`{"folder":"ZX/Pack","recursive":true}`); len(ts) != 3 {
		t.Fatal(ts)
	}
	if ts := req(`{"folder":"ZX/Pack","source":"music","recursive":false}`); len(ts) != 1 || ts[0].Name != "a.pt3" {
		t.Fatal(ts)
	}
	if ts := req(`{"recursive":true,"ids":[]}`); len(ts) != 0 {
		t.Fatal(ts)
	}
	id := trackID("music", "ZX/Pack/a.pt3")
	if _, e := a.db.Exec("INSERT INTO track_metadata VALUES(?,?,?)", id, "author", "Updated"); e != nil {
		t.Fatal(e)
	}
	if ts := req(`{"recursive":true,"query":"UPDATED","format":"pt3"}`); len(ts) != 1 || ts[0].ID != id {
		t.Fatal(ts)
	}
	if ts := req(`{"recursive":true,"groupField":"author","groupKey":"updated"}`); len(ts) != 1 || ts[0].ID != id {
		t.Fatal(ts)
	}
	w := httptest.NewRecorder()
	a.libraryTree(w, httptest.NewRequest("GET", "/api/library/tree", nil))
	var tree struct {
		Root    folderSummary
		Folders []folderSummary
		Formats []string
	}
	if json.Unmarshal(w.Body.Bytes(), &tree) != nil || tree.Root.Counts["all"] != 5 || tree.Root.Direct["all"] != 1 {
		t.Fatal(w.Body.String())
	}
	for _, f := range tree.Folders {
		if f.Path == "ZX/Pack" && (f.Counts["all"] != 3 || f.Direct["all"] != 2) {
			t.Fatal(f)
		}
	}
	w = httptest.NewRecorder()
	a.resolveTracks(w, httptest.NewRequest("POST", "/api/library/resolve", strings.NewReader(`["`+id+`","`+trackID("music", "ZX/Pack2/c.sid")+`~3","`+id+`"]`)))
	var ts []Track
	if json.Unmarshal(w.Body.Bytes(), &ts) != nil || len(ts) != 2 || ts[0].Author != "Updated" || ts[1].Songs != 3 {
		t.Fatal(w.Body.String())
	}
	if e := a.initStations(); e != nil {
		t.Fatal(e)
	}
	s := Station{ID: "test", Public: true, Name: "test", Formats: []string{"ts"}, Chip: "TurboSound", Platform: "ZX Spectrum", Family: "chiptune"}
	raw, _ := json.Marshal(s)
	if _, e := a.db.Exec("INSERT INTO stations VALUES(?,?,1)", s.ID, string(raw)); e != nil {
		t.Fatal(e)
	}
	r := httptest.NewRequest("GET", "/api/stations/test/tracks", nil)
	r.SetPathValue("id", "test")
	w = httptest.NewRecorder()
	a.stationTracks(w, r)
	if json.Unmarshal(w.Body.Bytes(), &ts) != nil || len(ts) != 1 || ts[0].Format != "ts" {
		t.Fatal(w.Body.String())
	}
	if _, e := a.db.Exec("UPDATE stations SET public=0"); e != nil {
		t.Fatal(e)
	}
	w = httptest.NewRecorder()
	a.stationTracks(w, r)
	if w.Code != 404 {
		t.Fatal(w.Code)
	}
}
func TestPersonalRadioSelective(t *testing.T) {
	a := setup(t)
	for i := 0; i < 80; i++ {
		path := strings.Repeat("x", i+1) + ".pt3"
		tr, _ := makeTrack("music", path, 100)
		a.tracks[tr.ID] = tr
	}
	excluded := trackID("music", "x.pt3")
	w := httptest.NewRecorder()
	a.personalRadio(w, httptest.NewRequest("POST", "/api/library/personal-radio", strings.NewReader(`{"likes":[],"dislikes":["`+excluded+`"],"recent":[],"weights":{}}`)))
	var ts []Track
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &ts) != nil || len(ts) != 50 {
		t.Fatal(w.Code, w.Body.String())
	}
	seen := map[string]bool{}
	for _, tr := range ts {
		if seen[tr.ID] || tr.ID == excluded {
			t.Fatal(tr)
		}
		seen[tr.ID] = true
	}
}
