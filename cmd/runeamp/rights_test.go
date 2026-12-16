package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPublicationRights(t *testing.T) {
	t.Setenv("RUNEAMP_INITIAL_PUBLICATION_POLICY", "private")
	a := setup(t)
	a.db.SetMaxOpenConns(1)
	ac, e := newAccounts(a.db, "admin", "password123")
	if e != nil {
		t.Fatal(e)
	}
	a.accounts = ac
	for _, init := range []func() error{a.initRights, a.initClaims, a.initStations, a.initShares} {
		if e := init(); e != nil {
			t.Fatal(e)
		}
	}
	root := a.roots["music"]
	if e := root.WriteFile("song.mp3", []byte("original"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := root.WriteFile("song.license", []byte("SPDX-License-Identifier: CC-BY-4.0"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := a.scan(); e != nil {
		t.Fatal(e)
	}
	id := trackID("music", "song.mp3")
	mux := http.NewServeMux()
	mux.HandleFunc("GET /media/{id}", a.media)
	mux.HandleFunc("GET /stream/{id}", a.stream)
	mux.HandleFunc("GET /library", a.library)
	mux.HandleFunc("POST /query", a.queryLibrary)
	mux.HandleFunc("POST /resolve", a.resolveTracks)
	mux.HandleFunc("GET /tree", a.libraryTree)
	mux.HandleFunc("GET /playlists", a.playlists)
	mux.HandleFunc("PUT /policy", ac.require("admin", a.rightsPolicy))
	mux.HandleFunc("PATCH /rights", ac.require("admin", a.rightsEdit))
	mux.HandleFunc("POST /candidates", ac.require("admin", a.rightsCandidates))
	mux.HandleFunc("POST /claim", a.submitClaim)
	mux.HandleFunc("GET /claims", ac.require("admin", a.rightsClaims))
	mux.HandleFunc("PATCH /claims", ac.require("admin", a.resolveClaim))
	mux.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) { ac.auth(w, r, false) })
	call := func(method, url, body string, c *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, url, strings.NewReader(body))
		r.Header.Set("X-RuneAmp-Request", "1")
		if c != nil {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		guard(mux, "", "").ServeHTTP(w, r)
		return w
	}
	check := func(w *httptest.ResponseRecorder, code int) {
		t.Helper()
		if w.Code != code {
			t.Fatalf("expected %d, got %d: %s", code, w.Code, w.Body.String())
		}
	}
	login := call("POST", "/login", `{"name":"admin","password":"password123"}`, nil)
	check(login, 200)
	cookie := login.Result().Cookies()[0]
	check(call("GET", "/media/"+id, "", nil), 404)
	check(call("GET", "/stream/"+id, "", nil), 404)
	check(call("GET", "/media/"+id, "", cookie), 200)
	if w := call("GET", "/library", "", nil); w.Body.String() != "[]\n" {
		t.Fatal(w.Body.String())
	}
	check(call("PUT", "/policy", `{"policy":"licensed"}`, nil), 401)
	check(call("PUT", "/policy", `{"policy":"licensed"}`, cookie), 200)
	check(call("GET", "/media/"+id, "", nil), 404)
	body := `{"ids":["` + id + `"],"license":"CC-BY-4.0","evidence":"explicit grant","visibility":"public","credit":"Author; original source"}`
	check(call("PATCH", "/rights", body, cookie), 200)
	check(call("GET", "/media/"+id, "", nil), 200)
	if w := call("GET", "/library", "", nil); !strings.Contains(w.Body.String(), "CC-BY-4.0") || !strings.Contains(w.Body.String(), "Author; original source") || strings.Contains(w.Body.String(), "explicit grant") {
		t.Fatal(w.Body.String())
	}
	if w := call("POST", "/candidates", `["`+id+`"]`, cookie); !strings.Contains(w.Body.String(), "song.license") {
		t.Fatal(w.Body.String())
	}
	if ts, e := a.selectStation(Station{Public: true, License: "CC-BY-4.0"}); e != nil || len(ts) != 1 {
		t.Fatal(ts, e)
	}
	// Legacy station license filters no longer affect selection.
	if ts, e := a.selectStation(Station{Public: true, License: "CC0-1.0"}); e != nil || len(ts) != 1 {
		t.Fatal(ts, e)
	}
	if v, e := a.resolveShare(shareRecord{Kind: "track", Target: id}); e != nil || len(v.Tracks) != 1 {
		t.Fatal(v, e)
	}
	if e := root.WriteFile("song.mp3", []byte("modified"), 0600); e != nil {
		t.Fatal(e)
	}
	check(call("GET", "/media/"+id, "", nil), 404)
	check(call("GET", "/stream/"+id, "", nil), 404)
	check(call("PATCH", "/rights", body, cookie), 200)
	check(call("GET", "/media/"+id, "", nil), 200)
	check(call("POST", "/claim", `{"trackId":"`+id+`","contact":"owner@example.test","reason":"Rights documentation"}`, nil), 200)
	check(call("GET", "/media/"+id, "", nil), 200)
	check(call("GET", "/claims", "", nil), 401)
	w := call("GET", "/claims", "", cookie)
	check(w, 200)
	var claims []rightsClaim
	if json.Unmarshal(w.Body.Bytes(), &claims) != nil || len(claims) != 1 {
		t.Fatal(w.Body.String())
	}
	check(call("PATCH", "/claims", `{"id":1,"action":"hide"}`, cookie), 200)
	check(call("GET", "/media/"+id, "", nil), 404)
	check(call("GET", "/stream/"+id, "", nil), 404)
	check(call("GET", "/media/"+id, "", cookie), 200)
	if v, e := a.resolveShare(shareRecord{Kind: "track", Target: id}); e == nil {
		t.Fatal(v)
	}
	if ts, e := a.selectStation(Station{Public: true}); e != nil || len(ts) != 0 {
		t.Fatal(ts, e)
	}
	// Reverting to permissive mode does not bypass the explicit takedown.
	check(call("PUT", "/policy", `{"policy":"unverified"}`, cookie), 200)
	check(call("GET", "/media/"+id, "", nil), 404)
}
func TestLicensePolicy(t *testing.T) {
	id := "0123456789abcdef0123456789abcdef"
	c := publicationCatalog{policy: "licensed", records: map[string]publicationRight{id: {License: "CC-BY-NC-4.0", Evidence: "source", Hash: "hash", Credit: "author", Visibility: "public"}}}
	if c.allowed(id) {
		t.Fatal("NC allowed in licensed mode")
	}
	c.policy = "noncommercial"
	if !c.allowed(id + "~2") {
		t.Fatal("NC denied or subsong did not inherit rights")
	}
	c.policy = "private"
	if c.allowed(id) {
		t.Fatal("private ignored")
	}
	c.policy = "unverified"
	if !c.allowed("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa") {
		t.Fatal("explicit unverified mode")
	}
	r := c.records[id]
	r.License = "reserved"
	c.records[id] = r
	if c.allowed(id) {
		t.Fatal("reserved allowed")
	}
	r.License = "CC-BY-4.0"
	r.Credit = ""
	c.records[id] = r
	if c.allowed(id) {
		t.Fatal("missing attribution allowed")
	}
}
