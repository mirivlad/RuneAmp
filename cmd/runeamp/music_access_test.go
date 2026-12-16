package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMusicAccessAudiencesAndInheritance(t *testing.T) {
	for _, tc := range []struct {
		name, role string
		levels     []string
		want       bool
	}{
		{"admin-private", "admin", []string{"private"}, true},
		{"listener-private", "listener", []string{"private"}, false},
		{"listener-registered", "listener", []string{"registered"}, true},
		{"guest-registered", "guest", []string{"registered"}, false},
		{"guest-public", "guest", []string{"public"}, true},
		{"guest-parent-restricts-child", "guest", []string{"registered", "public"}, false},
		{"listener-private-parent", "listener", []string{"private", "public"}, false},
		{"guest-inherit", "guest", []string{"public", "inherit", "public"}, true},
		{"missing-default", "guest", nil, false},
		{"inherit-default", "guest", []string{"inherit", "public"}, false},
		{"guest-invalid", "guest", []string{"public", "broken"}, false},
		{"unknown-role", "unknown", []string{"public"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := musicAccessAllowed(tc.role, tc.levels...); got != tc.want {
				t.Fatalf("got %v want %v", got, tc.want)
			}
		})
	}
}

func TestMusicAccessPolicyExplicitActivation(t *testing.T) {
	a := setup(t)
	if err := a.initSimpleAccess(); err != nil {
		t.Fatal(err)
	}
	get := func() map[string]any {
		w := httptest.NewRecorder()
		a.musicAccessPolicy(w, httptest.NewRequest("GET", "/", nil))
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		var v map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if v := get(); v["enabled"] != true || v["visibility"] != "private" {
		t.Fatal(v)
	}
	w := httptest.NewRecorder()
	a.musicAccessPolicy(w, httptest.NewRequest("PUT", "/", strings.NewReader(`{"visibility":"all"}`)))
	if w.Code != 400 {
		t.Fatal(w.Code)
	}
	if v := get(); v["enabled"] != true {
		t.Fatal(v)
	}
	w = httptest.NewRecorder()
	a.musicAccessPolicy(w, httptest.NewRequest("PUT", "/", strings.NewReader(`{"visibility":"registered"}`)))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if v := get(); v["enabled"] != true || v["visibility"] != "registered" {
		t.Fatal(v)
	}
	c, err := a.accessCatalog()
	if err != nil {
		t.Fatal(err)
	}
	track := Track{ID: strings.Repeat("a", 32), Source: "music", Path: "a.pt3"}
	if !c.allowedTrack(track, "listener") || c.allowedTrack(track, "guest") {
		t.Fatal("audiences ignored")
	}
}

func TestMusicAccessTrackUpdatesPreserveOldData(t *testing.T) {
	a := setup(t)
	seedLegacyAccess(t, a)
	if err := a.roots["music"].WriteFile("one.mp3", []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.scan(); err != nil {
		t.Fatal(err)
	}
	id := trackID("music", "one.mp3")
	if _, err := a.db.Exec(`INSERT INTO publication_rights(track_id,license,evidence,visibility,sha256,credit) VALUES(?,'CC0-1.0','old evidence','private','hash','old credit')`, id); err != nil {
		t.Fatal(err)
	}
	if err := a.initSimpleAccess(); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"ids": []string{id}, "visibility": "public"})
	w := httptest.NewRecorder()
	a.musicAccessTracks(w, httptest.NewRequest("PATCH", "/", bytes.NewReader(body)))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var current string
	if err := a.db.QueryRow("SELECT visibility FROM music_access_tracks WHERE track_id=?", id).Scan(&current); err != nil || current != "public" {
		t.Fatal(current, err)
	}
	var license, evidence, visibility, hash, credit string
	if err := a.db.QueryRow("SELECT license,evidence,visibility,sha256,credit FROM publication_rights WHERE track_id=?", id).Scan(&license, &evidence, &visibility, &hash, &credit); err != nil {
		t.Fatal(err)
	}
	if license != "CC0-1.0" || evidence != "old evidence" || visibility != "private" || hash != "hash" || credit != "old credit" {
		t.Fatal(license, evidence, visibility, hash, credit)
	}
}

func TestSimpleAccessMigrationDefaultsPrivate(t *testing.T) {
	a := setup(t)
	seedLegacyAccess(t, a)
	id := strings.Repeat("a", 32)
	if _, err := a.db.Exec("INSERT INTO publication_rights(track_id,license,evidence,visibility,sha256,credit) VALUES(?,'CC0-1.0','old','registered','hash','credit')", id); err != nil {
		t.Fatal(err)
	}
	if err := a.initSimpleAccess(); err != nil {
		t.Fatal(err)
	}
	c, err := a.accessCatalog()
	if err != nil {
		t.Fatal(err)
	}
	tr := Track{ID: id, Source: "music", Path: "test.pt3"}
	if c.allowedTrack(tr, "guest") || c.allowedTrack(tr, "listener") || !c.allowedTrack(tr, "admin") {
		t.Fatal("unsafe default", c)
	}
	if _, err = a.db.Exec("UPDATE music_access_config SET visibility='public'"); err != nil {
		t.Fatal(err)
	}
	if err = a.initSimpleAccess(); err != nil {
		t.Fatal(err)
	}
	c, err = a.accessCatalog()
	if err != nil {
		t.Fatal(err)
	}
	if c.allowedTrack(tr, "guest") || !c.allowedTrack(tr, "listener") {
		t.Fatal("restriction lost")
	}
	var evidence string
	if err = a.db.QueryRow("SELECT evidence FROM publication_rights WHERE track_id=?", id).Scan(&evidence); err != nil || evidence != "old" {
		t.Fatal(evidence, err)
	}
}

func seedLegacyAccess(t *testing.T, a *App) {
	t.Helper()
	if _, err := a.db.Exec(`CREATE TABLE publication_rights(track_id TEXT PRIMARY KEY,license TEXT NOT NULL,evidence TEXT NOT NULL,visibility TEXT NOT NULL,sha256 TEXT NOT NULL,credit TEXT NOT NULL);
 CREATE TABLE music_access_config(id INTEGER PRIMARY KEY,enabled INTEGER NOT NULL,visibility TEXT NOT NULL);
 INSERT INTO music_access_config VALUES(1,0,'private');`); err != nil {
		t.Fatal(err)
	}
}

func TestAccessFolderAndTrackRestrictions(t *testing.T) {
	a := setup(t)
	t.Setenv("RUNEAMP_INITIAL_MUSIC_ACCESS", "public")
	if err := a.initSimpleAccess(); err != nil {
		t.Fatal(err)
	}
	root := a.roots["music"]
	for _, dir := range []string{"album", "album/sub", "other"} {
		if err := root.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"album/a.mp3", "album/sub/b.mp3", "other/c.mp3"} {
		if err := root.WriteFile(name, []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.scan(); err != nil {
		t.Fatal(err)
	}
	folder := func(p, v string, recursive bool) {
		raw, _ := json.Marshal(folderAccessRule{Source: "music", Path: p, Visibility: v, Recursive: recursive})
		w := httptest.NewRecorder()
		a.folderAccessAPI(w, httptest.NewRequest("PUT", "/", bytes.NewReader(raw)))
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	count := func(role string, want int) {
		ts, err := a.filterAccessRole(a.trackSnapshot(), role)
		if err != nil || len(ts) != want {
			t.Fatal(role, len(ts), want, err)
		}
	}
	folder("album", "registered", true)
	folder("album/sub", "public", true)
	count("guest", 1)
	count("listener", 3)
	count("admin", 3)
	folder("album", "private", true)
	count("guest", 1)
	count("listener", 1)
	folder("album", "registered", false)
	count("guest", 2)
	count("listener", 3)
	raw, _ := json.Marshal(map[string]any{"ids": []string{trackID("music", "album/sub/b.mp3")}, "visibility": "private"})
	w := httptest.NewRecorder()
	a.musicAccessTracks(w, httptest.NewRequest("PATCH", "/", bytes.NewReader(raw)))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	count("guest", 1)
	count("listener", 2)
	if err := a.initSimpleAccess(); err != nil {
		t.Fatal(err)
	}
	count("listener", 2)
}
func TestFreshAccessDoesNotCreateLegacyTables(t *testing.T) {
	a := setup(t)
	if err := a.initSimpleAccess(); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := a.db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name LIKE 'rights_%' OR name='publication_rights' OR name='publication_policy'").Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
}
