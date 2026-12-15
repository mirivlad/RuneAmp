package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTrackInfoAudienceAndStaleEvidence(t *testing.T) {
	t.Setenv("RUNEAMP_INITIAL_PUBLICATION_POLICY", "private")
	a := providerApp(t)
	if e := a.initClaims(); e != nil {
		t.Fatal(e)
	}
	ac, e := newAccounts(a.db, "admin", "password123")
	if e != nil {
		t.Fatal(e)
	}
	a.accounts = ac
	b := []byte("track fixture")
	if e = a.roots["music"].WriteFile("one.mod", b, 0600); e != nil {
		t.Fatal(e)
	}
	if e = a.scan(); e != nil {
		t.Fatal(e)
	}
	id := trackID("music", "one.mod")
	sha := fmt.Sprintf("%x", sha256.Sum256(b))
	res := rightsSearchResult{ID: id, Hash: sha, State: "missing", External: []archiveHint{
		{Provider: "ModLand", Status: "identity", Source: "https://modland.com/pub/example.mod", Text: "По MD5 · private/path SECRET"},
		{Provider: "secret-provider", Status: "candidate", Source: "https://unknown.example/path?key=SECRET", Text: "SECRET", License: "CC0-1.0"},
		{Provider: "malicious name SECRET", Status: "identity", Source: "https://zxart.ee/tune/42", Text: "По SHA-256 · SECRET"},
	}, Local: []licenseCandidate{{License: "unknown", Source: "music/SECRET", Text: "SECRET"}}}
	if e = a.saveRightsSearchResult(&res, nil); e != nil {
		t.Fatal(e)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) { ac.auth(w, r, false) })
	mux.HandleFunc("GET /info/{id}", a.trackInfo)
	login := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/login", strings.NewReader(`{"name":"admin","password":"password123"}`))
	req.Header.Set("X-RuneAmp-Request", "1")
	guard(mux, "", "").ServeHTTP(login, req)
	if login.Code != 200 {
		t.Fatal(login.Code, login.Body.String())
	}
	cookie := login.Result().Cookies()[0]
	call := func(c *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/info/"+id, nil)
		if c != nil {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	if w := call(nil); w.Code != 404 {
		t.Fatal(w.Code, w.Body.String())
	}
	w := call(cookie)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "SECRET") || !strings.Contains(w.Body.String(), "identified") {
		t.Fatal(w.Code, w.Body.String())
	}
	// Set a hash-bound public license and allow it in the guest policy.
	if _, e = a.db.Exec("INSERT INTO publication_rights(track_id,license,evidence,visibility,sha256,credit) VALUES(?,'CC0-1.0','SECRET','public',?,'Test credit')", id, sha); e != nil {
		t.Fatal(e)
	}
	policy := httptest.NewRecorder()
	a.rightsPolicy(policy, httptest.NewRequest("PUT", "/policy", strings.NewReader(`{"guest":{"licenses":["CC0-1.0"]},"listener":{"licenses":[]}}`)))
	if policy.Code != 200 {
		t.Fatal(policy.Code, policy.Body.String())
	}
	w = call(nil)
	var v trackInfoView
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil || v.License != "CC0-1.0" || len(v.Sources) != 2 || strings.Contains(w.Body.String(), "SECRET") || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal(w.Code, w.Body.String())
	}
	// A recheck with no result must not discard verified historical identity.
	if e = a.saveRightsSearchResult(&rightsSearchResult{ID: id, Hash: sha, State: "missing"}, nil); e != nil {
		t.Fatal(e)
	}
	w = call(nil)
	v = trackInfoView{}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil || len(v.Sources) != 2 || v.Sources[0].Status != "previous-identity" || strings.Contains(w.Body.String(), "SECRET") {
		t.Fatal(w.Code, w.Body.String())
	}
	// Replacing the physical file invalidates saved provenance and rights.
	if e = a.roots["music"].WriteFile("one.mod", []byte("changed file"), 0600); e != nil {
		t.Fatal(e)
	}
	if w = call(nil); w.Code != 404 {
		t.Fatal(w.Code, w.Body.String())
	}
	w = call(cookie)
	v = trackInfoView{}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil || v.License != "unknown" || len(v.Sources) != 0 {
		t.Fatal(w.Code, w.Body.String())
	}
}
func TestPublicTrackSourceSanitization(t *testing.T) {
	for _, s := range []string{"https://user:secret@zxart.ee/tune/1", "https://zxart.ee/tune/1?secret=x", "http://zxart.ee/tune/1", "https://localhost/a", "https://modarchive.org/index.php?request=view_by_moduleid&query=42&key=x", "https://zxart.ee:443/tune/1", "https://zxart.ee/tune/1#token"} {
		if publicTrackSource(s) != "" {
			t.Fatal(s)
		}
	}
	if publicTrackSource("https://modarchive.org/index.php?request=view_by_moduleid&query=42") == "" {
		t.Fatal("valid URL rejected")
	}
}
