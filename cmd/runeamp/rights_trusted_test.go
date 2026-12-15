package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTrustedManifestLifecycle(t *testing.T) {
	a := providerApp(t)
	ac, e := newAccounts(a.db, "admin", "password123")
	if e != nil {
		t.Fatal(e)
	}
	a.accounts = ac
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) { ac.auth(w, r, false) })
	for _, method := range []string{"GET", "POST", "DELETE"} {
		mux.HandleFunc(method+" /trusted", ac.require("admin", a.trustedManifestAPI))
	}
	call := func(method, path string, body any, cookie *http.Cookie) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		r := httptest.NewRequest(method, path, strings.NewReader(string(b)))
		r.Header.Set("X-RuneAmp-Request", "1")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		guard(mux, "", "").ServeHTTP(w, r)
		return w
	}
	w := call("POST", "/login", map[string]string{"name": "admin", "password": "password123"}, nil)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	admin := w.Result().Cookies()[0]
	if w = call("GET", "/trusted", nil, nil); w.Code != 401 && w.Code != 403 {
		t.Fatal(w.Code)
	}
	files := map[string]string{"one.mod": "one bytes", "copy.mod": "one bytes", "manual.mod": "one bytes", "audio.mp3": "audio bytes", "conflict.mod": "conflicting bytes", "unknown.mod": "other bytes", "stale.mod": "stale bytes"}
	for name, b := range files {
		if e = a.roots["music"].WriteFile(name, []byte(b), 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e = a.roots["music"].WriteFile("conflict.mod.license", []byte("SPDX-License-Identifier: CC0-1.0"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = a.scan(); e != nil {
		t.Fatal(e)
	}
	id := func(name string) string { return trackID("music", name) }
	sha := func(name string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(files[name]))) }
	entry := func(name string) trustedGrant {
		return trustedGrant{SHA: sha(name), Author: "Test Artist", License: "CC-BY-NC-SA-4.0", Source: "https://artist.example.org/release", Evidence: "Verified author grant for this specific work."}
	}
	payload := map[string]any{"name": "Fixture collection", "scope": "Only the listed complete works", "confirmed": false, "entries": []trustedGrant{entry("one.mod"), entry("audio.mp3"), entry("conflict.mod"), entry("stale.mod")}}
	if w = call("POST", "/trusted", payload, admin); w.Code != 400 {
		t.Fatal(w.Code, w.Body.String())
	}
	payload["confirmed"] = true
	if w = call("POST", "/trusted", payload, admin); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var manifests []trustedManifest
	if e = json.Unmarshal(w.Body.Bytes(), &manifests); e != nil || len(manifests) != 1 || manifests[0].Count != 4 || manifests[0].ApprovedBy != "admin" {
		t.Fatal(w.Body.String(), e)
	}
	mid := manifests[0].ID
	if page := call("GET", fmt.Sprintf("/trusted?before=%d", mid), nil, admin); page.Code != 200 || strings.TrimSpace(page.Body.String()) != "[]" {
		t.Fatal(page.Code, page.Body.String())
	}
	if w = call("POST", "/trusted", payload, admin); w.Code != 409 {
		t.Fatal("duplicate active grant", w.Code, w.Body.String())
	}
	if w = call("GET", fmt.Sprintf("/trusted?id=%d", mid), nil, admin); w.Code != 200 || !strings.Contains(w.Body.String(), sha("one.mod")) {
		t.Fatal(w.Code, w.Body.String())
	}
	if _, e = a.db.Exec("INSERT INTO publication_rights(track_id,license,evidence,visibility,sha256,credit) VALUES(?,'reserved','manual decision','private',?,'')", id("manual.mod"), sha("manual.mod")); e != nil {
		t.Fatal(e)
	}
	if e = a.prepareRightsSearchMode("all", true, true); e != nil {
		t.Fatal(e)
	}
	plan := &rightsLookupPlan{app: a, local: []rightsProvider{{ID: "trusted-manifest", Name: "Trusted", Lookup: func(_ context.Context, in rightsLookup) []archiveHint { return a.trustedRightsLookup(in) }}}}
	if e = a.runRightsSearchWithPlan(context.Background(), plan); e != nil {
		t.Fatal(e)
	}
	c, e := a.publicationCatalog()
	if e != nil {
		t.Fatal(e)
	}
	for _, name := range []string{"one.mod", "copy.mod", "audio.mp3", "stale.mod"} {
		v := c.right(id(name))
		if v.License != "CC-BY-NC-SA-4.0" || v.Visibility != "private" || v.Hash != sha(name) {
			t.Fatal(name, v)
		}
	}
	for _, name := range []string{"conflict.mod", "unknown.mod"} {
		if v := c.right(id(name)); v.License != "unknown" {
			t.Fatal(name, v)
		}
	}
	if c.right(id("manual.mod")).License != "reserved" {
		t.Fatal("manual overwritten")
	}
	// Explicit publication using unchanged evidence must remain dependent.
	edit := func(name, license, evidence, visibility, credit string) {
		b, _ := json.Marshal(map[string]any{"ids": []string{id(name)}, "license": license, "evidence": evidence, "visibility": visibility, "credit": credit})
		w := httptest.NewRecorder()
		a.rightsEdit(w, httptest.NewRequest("PATCH", "/rights", strings.NewReader(string(b))))
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	old := c.right(id("one.mod"))
	edit("one.mod", old.License, old.Evidence, "public", old.Credit)
	edit("copy.mod", "CC0-1.0", "Independent manual evidence", "private", "")
	// Simulate a staged automatic result that has not been committed yet.
	h := a.trustedRightsLookup(rightsLookup{SHA: sha("stale.mod")})
	tr := Track{Name: "staged.mod"}
	v, ok := automaticRight(tr, nil, h)
	if !ok || v.TrustedManifest != mid {
		t.Fatal(v, h)
	}
	if w = call("DELETE", "/trusted", map[string]any{"id": mid, "reason": "Permission withdrawn by author", "confirmed": true}, admin); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if e = a.saveRightsSearchResult(&rightsSearchResult{ID: "staged", Hash: sha("stale.mod"), State: "review", External: h}, &v); e != nil {
		t.Fatal(e)
	}
	c, e = a.publicationCatalog()
	if e != nil {
		t.Fatal(e)
	}
	for _, name := range []string{"one.mod", "audio.mp3", "stale.mod"} {
		v := c.right(id(name))
		if v.License != "unknown" || v.Visibility != "private" {
			t.Fatal(name, v)
		}
	}
	if c.right(id("copy.mod")).License != "CC0-1.0" || c.right(id("manual.mod")).License != "reserved" || c.right("staged").License != "unknown" {
		t.Fatal("revocation touched independent rights or stale grant applied")
	}
	if h = a.trustedRightsLookup(rightsLookup{SHA: sha("one.mod")}); len(h) != 1 || h[0].Status != "not-found" {
		t.Fatal(h)
	}
	if e = a.initTrustedRights(); e != nil {
		t.Fatal(e)
	}
	if w = call("GET", "/trusted", nil, admin); w.Code != 200 || !strings.Contains(w.Body.String(), "Permission withdrawn by author") {
		t.Fatal(w.Code, w.Body.String())
	}
}
