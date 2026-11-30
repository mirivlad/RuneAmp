package main

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMetadataExtractionAndOverrides(t *testing.T) {
	a := setup(t)
	b := bytes.Repeat([]byte{' '}, 203)
	copy(b, []byte("ProTracker 3.5 compilation of "))
	copy(b[30:], []byte("Example song"))
	copy(b[62:], []byte(" by "))
	copy(b[66:], []byte("Example author"))
	b[98] = 32
	for _, name := range []string{"a.pt3", "b.pt3"} {
		if e := a.roots["music"].WriteFile(name, b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e := a.scan(); e != nil {
		t.Fatal(e)
	}
	id1, id2 := trackID("music", "a.pt3"), trackID("music", "b.pt3")
	if x := a.tracks[id1]; x.Author != "Example author" || x.Title != "Example song" {
		t.Fatal(x)
	}
	call := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		a.updateMetadata(w, httptest.NewRequest("PATCH", "/api/admin/metadata", strings.NewReader(body)))
		return w
	}
	get := func() map[string]Track {
		w := httptest.NewRecorder()
		a.library(w, httptest.NewRequest("GET", "/api/library", nil))
		var ts []Track
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &ts) != nil {
			t.Fatal(w.Body.String())
		}
		m := map[string]Track{}
		for _, x := range ts {
			m[x.ID] = x
		}
		return m
	}
	if w := call(`{"ids":["` + id1 + `","` + id2 + `"],"fields":{"author":"New author","group":"Demo group","year":"1998"}}`); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if e := a.scan(); e != nil {
		t.Fatal(e)
	}
	for _, x := range get() {
		if x.Author != "New author" || x.Group != "Demo group" || x.Year != "1998" {
			t.Fatal(x)
		}
	}
	if w := call(`{"ids":["` + id1 + `","missing"],"fields":{"author":"wrong"}}`); w.Code != 404 {
		t.Fatal(w.Body.String())
	}
	if get()[id1].Author != "New author" {
		t.Fatal("partial update")
	}
	if w := call(`{"ids":["` + id1 + `"],"fields":{"author":null,"group":""}}`); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if x := get()[id1]; x.Author != "Example author" || x.Group != "" || x.Year != "1998" {
		t.Fatal(x)
	}
	if x := get()[id2]; x.Author != "New author" || x.Group != "Demo group" {
		t.Fatal(x)
	}
	if w := call(`{"ids":["` + id1 + `"],"fields":{"path":"forbidden"}}`); w.Code != 400 {
		t.Fatal(w.Body.String())
	}
	original, e := a.roots["music"].ReadFile("a.pt3")
	if e != nil || !bytes.Equal(original, b) {
		t.Fatal("original changed", e)
	}
}
func TestMetadataPermissions(t *testing.T) {
	a := setup(t)
	ac, e := newAccounts(a.db, "admin", "admin-secret")
	if e != nil {
		t.Fatal(e)
	}
	h := guard(ac.require("admin", a.updateMetadata), "", "")
	call := func(cookie *http.Cookie, header bool) int {
		r := httptest.NewRequest("PATCH", "/api/admin/metadata", strings.NewReader("{}"))
		if cookie != nil {
			r.AddCookie(cookie)
		}
		if header {
			r.Header.Set("X-RuneAmp-Request", "1")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	login := func(name, pass string, register bool) *http.Cookie {
		w := httptest.NewRecorder()
		ac.auth(w, httptest.NewRequest("POST", "/api/login", strings.NewReader(`{"name":"`+name+`","password":"`+pass+`"}`)), register)
		if w.Code != 200 {
			t.Fatal(w.Body.String())
		}
		return w.Result().Cookies()[0]
	}
	if code := call(nil, true); code != 401 {
		t.Fatal(code)
	}
	if code := call(login("listener", "simple123", true), true); code != 403 {
		t.Fatal(code)
	}
	admin := login("admin", "admin-secret", false)
	if code := call(admin, false); code != 403 {
		t.Fatal(code)
	}
	if code := call(admin, true); code != 400 {
		t.Fatal(code)
	}
}

func TestMetadataImport(t *testing.T) {
	a := setup(t)
	a.musicWritable = true
	b := bytes.Repeat([]byte{' '}, 203)
	copy(b, []byte("ProTracker 3.5 compilation of "))
	copy(b[30:], []byte("Title"))
	copy(b[62:], []byte(" by "))
	copy(b[66:], []byte("Composer"))
	b[98] = 32
	var upload bytes.Buffer
	m := multipart.NewWriter(&upload)
	f, e := m.CreateFormFile("file", "single.pt3")
	if e != nil {
		t.Fatal(e)
	}
	f.Write(b)
	m.Close()
	req := httptest.NewRequest("POST", "/api/upload", &upload)
	req.Header.Set("Content-Type", m.FormDataContentType())
	w := httptest.NewRecorder()
	a.upload(w, req)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if w := zipRequest(t, a, ".", "Collection.zip", zipData(t, zipEntry{"packed.pt3", b, 0})); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if len(a.tracks) != 2 {
		t.Fatal(len(a.tracks))
	}
	for _, x := range a.tracks {
		if x.Author != "Composer" || x.Title != "Title" {
			t.Fatal(x)
		}
	}
}
