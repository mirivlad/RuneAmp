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
	a := providerApp(t)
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
	if v := get(); v["enabled"] != false || v["visibility"] != "private" {
		t.Fatal(v)
	}
	w := httptest.NewRecorder()
	a.musicAccessPolicy(w, httptest.NewRequest("PUT", "/", strings.NewReader(`{"visibility":"all"}`)))
	if w.Code != 400 {
		t.Fatal(w.Code)
	}
	if v := get(); v["enabled"] != false {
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
	c, err := a.publicationCatalog()
	if err != nil {
		t.Fatal(err)
	}
	track := Track{ID: strings.Repeat("a", 32), Source: "music", Path: "a.pt3"}
	if !c.allowedTrack(track, "listener") || c.allowedTrack(track, "guest") {
		t.Fatal("audiences ignored")
	}
}

func TestMusicAccessTrackUpdatesPreserveOldData(t *testing.T) {
	a := providerApp(t)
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
	body, _ := json.Marshal(map[string]any{"ids": []string{id}, "visibility": "public"})
	w := httptest.NewRecorder()
	a.musicAccessTracks(w, httptest.NewRequest("PATCH", "/", bytes.NewReader(body)))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var license, evidence, visibility, hash, credit string
	if err := a.db.QueryRow("SELECT license,evidence,visibility,sha256,credit FROM publication_rights WHERE track_id=?", id).Scan(&license, &evidence, &visibility, &hash, &credit); err != nil {
		t.Fatal(err)
	}
	if license != "CC0-1.0" || evidence != "old evidence" || visibility != "public" || hash != "hash" || credit != "old credit" {
		t.Fatal(license, evidence, visibility, hash, credit)
	}
}

func TestSimpleAccessMigrationDefaultsPrivate(t *testing.T) {
	a := setup(t)
	if err := a.initRights(); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("a", 32)
	if _, err := a.db.Exec("INSERT INTO publication_rights(track_id,license,evidence,visibility,sha256,credit) VALUES(?,'CC0-1.0','old','registered','hash','credit')", id); err != nil {
		t.Fatal(err)
	}
	if err := a.initSimpleAccess(); err != nil {
		t.Fatal(err)
	}
	c, err := a.publicationCatalog()
	if err != nil {
		t.Fatal(err)
	}
	tr := Track{ID: id, Source: "music", Path: "test.pt3"}
	if !c.simpleAccess || c.allowedTrack(tr, "guest") || c.allowedTrack(tr, "listener") || !c.allowedTrack(tr, "admin") {
		t.Fatal("unsafe default", c)
	}
	if _, err = a.db.Exec("UPDATE music_access_config SET visibility='public'"); err != nil {
		t.Fatal(err)
	}
	if err = a.initSimpleAccess(); err != nil {
		t.Fatal(err)
	}
	c, err = a.publicationCatalog()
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
