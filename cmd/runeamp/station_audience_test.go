package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStationPlaybackUsesAuthenticatedAudience(t *testing.T) {
	t.Setenv("RUNEAMP_INITIAL_PUBLICATION_POLICY", "private")
	a := setup(t)
	a.db.SetMaxOpenConns(1)
	ac, e := newAccounts(a.db, "admin", "password123")
	if e != nil {
		t.Fatal(e)
	}
	a.accounts = ac
	for _, init := range []func() error{a.initRights, a.initClaims, a.initStations} {
		if e = init(); e != nil {
			t.Fatal(e)
		}
	}
	for _, name := range []string{"one.pt3", "two.pt3"} {
		if e = a.roots["music"].WriteFile(name, []byte("fixture"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e = a.scan(); e != nil {
		t.Fatal(e)
	}
	s := Station{ID: "test", Name: "Test", Public: true, Formats: []string{"pt3"}, Profile: "balanced"}
	raw, _ := json.Marshal(s)
	if _, e = a.db.Exec("INSERT INTO stations VALUES(?,?,1)", s.ID, string(raw)); e != nil {
		t.Fatal(e)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) { ac.auth(w, r, false) })
	mux.HandleFunc("POST /register", func(w http.ResponseWriter, r *http.Request) { ac.auth(w, r, true) })
	mux.HandleFunc("GET /stations", a.stationList(false))
	mux.HandleFunc("GET /stations/{id}/tracks", a.stationTracks)
	mux.HandleFunc("POST /stations/{id}/start", a.stationStart)
	mux.HandleFunc("POST /preview", ac.require("admin", a.stationPreview))
	mux.HandleFunc("GET /counts", ac.require("admin", a.stationCounts))
	call := func(method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-RuneAmp-Request", "1")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		guard(mux, "", "").ServeHTTP(w, r)
		return w
	}
	login := func(path, name string) *http.Cookie {
		w := call("POST", path, `{"name":"`+name+`","password":"password123"}`, nil)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Result().Cookies()[0]
	}
	admin, listener := login("/login", "admin"), login("/register", "listener")
	for _, v := range []struct {
		name   string
		cookie *http.Cookie
		count  int
	}{{"guest", nil, 0}, {"listener", listener, 0}, {"admin", admin, 2}} {
		t.Run(v.name, func(t *testing.T) {
			w := call("GET", "/stations/test/tracks", "", v.cookie)
			var tracks []Track
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &tracks) != nil || len(tracks) != v.count {
				t.Fatal(w.Code, w.Body.String())
			}
			w = call("POST", "/stations/test/start", "{}", v.cookie)
			dec := json.NewDecoder(w.Body)
			var h stationStartHeader
			var pool []Track
			if w.Code != 200 || dec.Decode(&h) != nil || dec.Decode(&pool) != nil || h.Count != v.count || len(pool) != v.count || (h.First != nil) != (v.count > 0) {
				t.Fatal(w.Code, h, pool)
			}
		})
	}
	// Administrative preview is distinct from the real guest selection.
	w := call("POST", "/preview?audience=admin", string(raw), admin)
	var counts map[string]int
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &counts) != nil || counts["count"] != 2 || counts["guestCount"] != 0 || counts["listenerCount"] != 0 {
		t.Fatal(w.Code, w.Body.String())
	}
	w = call("POST", "/preview", string(raw), admin)
	if w.Code != 200 || w.Body.String() != "{\"count\":0}\n" {
		t.Fatal(w.Code, w.Body.String())
	}
	w = call("GET", "/counts?audience=admin", "", admin)
	if w.Code != 200 || w.Body.String() != "{\"test\":2}\n" {
		t.Fatal(w.Code, w.Body.String())
	}
	if w = call("POST", "/preview?audience=admin", string(raw), listener); w.Code != 403 {
		t.Fatal(w.Code)
	}
	// The query cannot elevate an anonymous or listener's role.
	if w = call("GET", "/stations/test/tracks?audience=admin", "", nil); w.Code != 200 || w.Body.String() != "[]\n" {
		t.Fatal(w.Code, w.Body.String())
	}
	// A track licensed for listeners only is neither exposed to guests nor
	// excluded for authenticated listeners.
	w = httptest.NewRecorder()
	a.rightsPolicy(w, httptest.NewRequest("PUT", "/policy", strings.NewReader(`{"guest":{"licenses":[]},"listener":{"licenses":["CC0-1.0"]}}`)))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	a.rightsEdit(w, httptest.NewRequest("PATCH", "/rights", strings.NewReader(`{"ids":["`+trackID("music", "one.pt3")+`"],"license":"CC0-1.0","visibility":"registered","evidence":"fixture"}`)))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	for _, v := range []struct {
		cookie *http.Cookie
		count  int
	}{{nil, 0}, {listener, 1}, {admin, 2}} {
		w = call("GET", "/stations", "", v.cookie)
		var stations []Station
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &stations) != nil || (len(stations) > 0) != (v.count > 0) {
			t.Fatal(w.Code, w.Body.String())
		}
		w = call("GET", "/stations/test/tracks", "", v.cookie)
		var tracks []Track
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &tracks) != nil || len(tracks) != v.count {
			t.Fatal(w.Code, w.Body.String())
		}
		w = call("POST", "/stations/test/start", "{}", v.cookie)
		var h stationStartHeader
		if w.Code != 200 || json.NewDecoder(w.Body).Decode(&h) != nil || h.Count != v.count {
			t.Fatal(w.Code, h)
		}
	}

}

func TestStationSimpleAccessAudience(t *testing.T) {
	t.Setenv("RUNEAMP_INITIAL_MUSIC_ACCESS", "private")
	a := setup(t)
	a.db.SetMaxOpenConns(1)
	ac, e := newAccounts(a.db, "admin", "password123")
	if e != nil {
		t.Fatal(e)
	}
	a.accounts = ac
	for _, init := range []func() error{a.initSimpleAccess, a.initStations} {
		if e = init(); e != nil {
			t.Fatal(e)
		}
	}
	for _, name := range []string{"one.pt3", "two.pt3"} {
		if e = a.roots["music"].WriteFile(name, []byte("fixture"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e = a.scan(); e != nil {
		t.Fatal(e)
	}
	s := Station{ID: "test", Name: "Test", Public: true, Formats: []string{"pt3"}, Profile: "balanced"}
	raw, _ := json.Marshal(s)
	if _, e = a.db.Exec("INSERT INTO stations VALUES(?,?,1)", s.ID, string(raw)); e != nil {
		t.Fatal(e)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) { ac.auth(w, r, false) })
	mux.HandleFunc("POST /register", func(w http.ResponseWriter, r *http.Request) { ac.auth(w, r, true) })
	mux.HandleFunc("GET /stations", a.stationList(false))
	mux.HandleFunc("GET /stations/{id}/tracks", a.stationTracks)
	mux.HandleFunc("POST /stations/{id}/start", a.stationStart)
	mux.HandleFunc("POST /preview", ac.require("admin", a.stationPreview))
	mux.HandleFunc("GET /counts", ac.require("admin", a.stationCounts))
	call := func(method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-RuneAmp-Request", "1")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		guard(mux, "", "").ServeHTTP(w, r)
		return w
	}
	login := func(path, name string) *http.Cookie {
		w := call("POST", path, `{"name":"`+name+`","password":"password123"}`, nil)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Result().Cookies()[0]
	}
	admin, listener := login("/login", "admin"), login("/register", "listener")
	for _, v := range []struct {
		name   string
		cookie *http.Cookie
		count  int
	}{{"guest", nil, 0}, {"listener", listener, 0}, {"admin", admin, 2}} {
		t.Run(v.name, func(t *testing.T) {
			w := call("GET", "/stations/test/tracks", "", v.cookie)
			var tracks []Track
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &tracks) != nil || len(tracks) != v.count {
				t.Fatal(w.Code, w.Body.String())
			}
			w = call("POST", "/stations/test/start", "{}", v.cookie)
			dec := json.NewDecoder(w.Body)
			var h stationStartHeader
			var pool []Track
			if w.Code != 200 || dec.Decode(&h) != nil || dec.Decode(&pool) != nil || h.Count != v.count || len(pool) != v.count || (h.First != nil) != (v.count > 0) {
				t.Fatal(w.Code, h, pool)
			}
		})
	}
	// Administrative preview is distinct from the real guest selection.
	w := call("POST", "/preview?audience=admin", string(raw), admin)
	var counts map[string]int
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &counts) != nil || counts["count"] != 2 || counts["guestCount"] != 0 || counts["listenerCount"] != 0 {
		t.Fatal(w.Code, w.Body.String())
	}
	w = call("POST", "/preview", string(raw), admin)
	if w.Code != 200 || w.Body.String() != "{\"count\":0}\n" {
		t.Fatal(w.Code, w.Body.String())
	}
	w = call("GET", "/counts?audience=admin", "", admin)
	if w.Code != 200 || w.Body.String() != "{\"test\":2}\n" {
		t.Fatal(w.Code, w.Body.String())
	}
	if w = call("POST", "/preview?audience=admin", string(raw), listener); w.Code != 403 {
		t.Fatal(w.Code)
	}
	// The query cannot elevate an anonymous or listener's role.
	if w = call("GET", "/stations/test/tracks?audience=admin", "", nil); w.Code != 200 || w.Body.String() != "[]\n" {
		t.Fatal(w.Code, w.Body.String())
	}
	// A track available for listeners only is neither exposed to guests nor
	// excluded for authenticated listeners.
	w = httptest.NewRecorder()
	a.musicAccessPolicy(w, httptest.NewRequest("PUT", "/policy", strings.NewReader(`{"visibility":"registered"}`)))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	a.musicAccessTracks(w, httptest.NewRequest("PATCH", "/access", strings.NewReader(`{"ids":["`+trackID("music", "two.pt3")+`"],"visibility":"private"}`)))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	for _, v := range []struct {
		cookie *http.Cookie
		count  int
	}{{nil, 0}, {listener, 1}, {admin, 2}} {
		w = call("GET", "/stations", "", v.cookie)
		var stations []Station
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &stations) != nil || (len(stations) > 0) != (v.count > 0) {
			t.Fatal(w.Code, w.Body.String())
		}
		w = call("GET", "/stations/test/tracks", "", v.cookie)
		var tracks []Track
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &tracks) != nil || len(tracks) != v.count {
			t.Fatal(w.Code, w.Body.String())
		}
		w = call("POST", "/stations/test/start", "{}", v.cookie)
		var h stationStartHeader
		if w.Code != 200 || json.NewDecoder(w.Body).Decode(&h) != nil || h.Count != v.count {
			t.Fatal(w.Code, h)
		}
	}

}
