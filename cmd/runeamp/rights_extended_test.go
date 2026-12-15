package main

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type rightsTransport func(*http.Request) (*http.Response, error)

func (f rightsTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func archiveResponse(text string) *http.Response {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(text)), Header: make(http.Header)}
}
func licenseHTML(text string) string {
	return `<h2><img src="style/images/icons/text_columns.png" border="0" alt="License" class="famicon">&nbsp;License</h2><ul class='nolist'><li class="stats">Licensed under the ` + text + `</li></ul>`
}
func TestExternalLicenseHints(t *testing.T) {
	for _, c := range []struct{ html, lic, state string }{
		{licenseHTML(`<a href="https://creativecommons.org/licenses/publicdomain/">Public Domain license</a>`), "public-domain", "candidate"},
		{licenseHTML(`<a href="https://creativecommons.org/licenses/by-nc-sa/3.0/">Creative Commons</a>`), "CC-BY-NC-SA-3.0", "candidate"},
		{licenseHTML(`<a href="https://modarchive.org/index.php?terms-upload">Mod Archive Distribution license</a>`), "", "archive-only"},
		{licenseHTML(`<a href="https://creativecommons.org/licenses/by-nd/4.0/">CC BY-ND</a>`), "", "review"},
		{`<footer><a href="https://creativecommons.org/licenses/by/4.0/">site license</a></footer>`, "", "no-license"},
	} {
		h := modArchiveHint(c.html, "https://modarchive.org/")
		if h.License != c.lic || h.Status != c.state {
			t.Fatalf("%+v for %s", h, c.html)
		}
	}
	calls := 0
	c := &http.Client{Transport: rightsTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		switch r.URL.Host {
		case "api.modarchive.org":
			q := r.URL.Query()
			if q.Get("request") != "search" || q.Get("type") != "hash" || q.Get("query") != "abc" || q.Get("key") != "private-key" {
				t.Fatal("wrong API request")
			}
			return archiveResponse(`<modarchive><module><id>201827</id><md5>abc</md5></module><module><id>7</id><md5>different</md5></module></modarchive>`), nil
		case "modarchive.org":
			if r.URL.Query().Get("query") != "201827" || strings.Contains(r.URL.String(), "private-key") {
				t.Fatal("bad page request")
			}
			return archiveResponse(licenseHTML(`<a href="https://creativecommons.org/licenses/by/3.0/">CC BY 3.0</a>`)), nil
		default:
			t.Fatalf("unexpected host %s", r.URL.Host)
			return nil, errors.New("bad host")
		}
	})}
	if detectLicense("https://creativecommons.org/licenses/by/3.0/de/") != "" || detectLicense("CC-BY-3.0-DE") != "" || detectLicense("CC-BY-3.0 CC-BY-NC-3.0") != "" {
		t.Fatal("ambiguous or ported license inferred")
	}
	hints := modArchiveLookup(context.Background(), c, "private-key", "abc")
	if len(hints) != 1 || hints[0].License != "CC-BY-3.0" || calls != 2 {
		t.Fatal(hints, calls)
	}
	if h := modArchiveLookup(context.Background(), c, "", "abc"); h[0].Status != "not-configured" || calls != 2 {
		t.Fatal(h)
	}
	a := setup(t)
	a.db.SetMaxOpenConns(1)
	record := `{"id":42,"url":"https://zxart.ee/eng/music/test/","license":"CC-BY-3.0"}`
	if _, e := a.db.Exec("INSERT INTO zxart_catalog(id,record,hash) VALUES(42,?,?)", record, "hash"); e != nil {
		t.Fatal(e)
	}
	hints = a.zxArchiveLookup(context.Background(), c, "hash")
	if len(hints) != 1 || hints[0].License != "CC-BY-3.0" || hints[0].Exact || calls != 2 {
		t.Fatal(hints, calls)
	}
	if h := a.zxArchiveLookup(context.Background(), c, "different"); len(h) != 1 || h[0].Status != "not-found" {
		t.Fatal(h)
	}
}
func TestZXLicenseCandidateVerification(t *testing.T) {
	a := setup(t)
	a.db.SetMaxOpenConns(1)
	data := []byte("original module bytes")
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])
	record := `{"id":7,"title":"Title","originalFileName":"test.pt3","type":"pt3","url":"https://zxart.ee/eng/music/test/","originalUrl":"https://zxart.ee/file/id:7/","license":"CC-BY-3.0"}`
	if _, e := a.db.Exec("INSERT INTO zxart_catalog(id,record,hash) VALUES(7,?,'')", record); e != nil {
		t.Fatal(e)
	}
	calls := 0
	c := &http.Client{Transport: rightsTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "zxart.ee" || r.URL.Path != "/file/id:7/" {
			t.Fatal(r.URL)
		}
		return archiveResponse(string(data)), nil
	})}
	zc := &zxClient{client: c, origin: "https://zxart.ee"}
	a.verifyZXRightsCandidates(context.Background(), Track{ID: "0123456789abcdef0123456789abcdef", Name: "test.pt3", Format: "pt3", Metadata: Metadata{Title: "Title"}}, sha, zc)
	hints := a.zxArchiveLookup(context.Background(), c, sha)
	if calls != 1 || len(hints) != 1 || hints[0].License != "CC-BY-3.0" || hints[0].Exact {
		t.Fatal(calls, hints)
	}
	if e := a.initRights(); e != nil {
		t.Fatal(e)
	}
	n := 0
	lookup := func() []archiveHint { n++; return hints }
	a.rightsArchiveCached("zx:"+sha, lookup)
	a.rightsArchiveCached("zx:"+sha, lookup)
	if n != 1 {
		t.Fatal("cache not reused", n)
	}
}
func TestRightsCopiesAndMail(t *testing.T) {
	t.Setenv("RUNEAMP_INITIAL_PUBLICATION_POLICY", "unverified")
	a := setup(t)
	a.db.SetMaxOpenConns(1)
	if e := a.initRights(); e != nil {
		t.Fatal(e)
	}
	if e := a.initClaims(); e != nil {
		t.Fatal(e)
	}
	root := a.roots["music"]
	for n, b := range map[string]string{"original.mp3": "identical", "copy.mp3": "identical", "other.mp3": "different", "variant.mp3": "new arrangement"} {
		if e := root.WriteFile(n, []byte(b), 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e := a.scan(); e != nil {
		t.Fatal(e)
	}
	id := func(n string) string { return trackID("music", n) }
	a.mu.Lock()
	for _, n := range []string{"original.mp3", "variant.mp3"} {
		x := a.tracks[id(n)]
		x.Author = "Composer"
		x.Title = "Song"
		a.tracks[id(n)] = x
	}
	a.mu.Unlock()
	call := func(h http.HandlerFunc, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/", strings.NewReader(body))
		w := httptest.NewRecorder()
		h(w, r)
		return w
	}
	check := func(w *httptest.ResponseRecorder, code int) {
		t.Helper()
		if w.Code != code {
			t.Fatalf("%d: %s", w.Code, w.Body.String())
		}
	}
	check(call(a.submitClaim, `{"trackId":"`+id("original.mp3")+`","contact":"author@example.test","reason":"Original music rights documentation"}`), 200)
	w := call(a.claimCopies, `{"id":1}`)
	check(w, 200)
	var copies claimCopies
	if json.Unmarshal(w.Body.Bytes(), &copies) != nil || len(copies.Exact) != 1 || copies.Exact[0].ID != id("copy.mp3") || len(copies.Possible) != 1 || copies.Possible[0].ID != id("variant.mp3") {
		t.Fatal(w.Body.String())
	}
	now := time.Now()
	attempts := 0
	sender := func(id int64) error {
		attempts++
		if id != 1 {
			t.Fatal(id)
		}
		if attempts == 1 {
			return errors.New("temporary")
		}
		return nil
	}
	if !a.processRightsMail(now, sender) || a.processRightsMail(now.Add(30*time.Second), sender) || !a.processRightsMail(now.Add(2*time.Minute), sender) || a.processRightsMail(now.Add(3*time.Minute), sender) || attempts != 2 {
		t.Fatal(attempts)
	}
	// Only selected possible matches may be accepted, never unrelated track IDs.
	check(call(a.resolveClaim, `{"id":1,"action":"hide","selected":["`+id("other.mp3")+`"]}`), 409)
	check(call(a.resolveClaim, `{"id":1,"action":"hide","note":"Rights verified","selected":["`+id("variant.mp3")+`"]}`), 200)
	media := func(name string) int {
		r := httptest.NewRequest("GET", "/media/"+id(name), nil)
		r.SetPathValue("id", id(name))
		w := httptest.NewRecorder()
		a.media(w, r)
		return w.Code
	}
	for _, n := range []string{"original.mp3", "copy.mp3", "variant.mp3"} {
		if media(n) != 404 {
			t.Fatal(n)
		}
	}
	if media("other.mp3") != 200 {
		t.Fatal("same-size unrelated file was blocked")
	}
	if e := root.WriteFile("reimport.mp3", []byte("identical"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := a.scan(); e != nil {
		t.Fatal(e)
	}
	if media("reimport.mp3") != 404 {
		t.Fatal("reimport bypass")
	}
	if ts, e := a.filterRights(a.trackSnapshot(), false); e != nil || len(ts) != 1 || ts[0].ID != id("other.mp3") {
		t.Fatal(ts, e)
	}
	// Active claims override even a later explicit grant; release alone does not publish existing tracks.
	edit := `{"ids":["` + id("copy.mp3") + `"],"license":"CC0-1.0","evidence":"verified source","visibility":"public"}`
	check(call(a.rightsEdit, edit), 409)
	check(call(a.releaseClaim, `{"id":1,"note":"Confirmed permission from owner"}`), 200)
	if media("copy.mp3") != 404 || media("reimport.mp3") != 404 {
		t.Fatal("released copy republished without review")
	}
	check(call(a.rightsEdit, edit), 200)
	if media("copy.mp3") != 200 {
		t.Fatal("explicit republication failed")
	}
	// Reopening initializes tables idempotently; previous decision remains.
	if e := a.initClaims(); e != nil {
		t.Fatal(e)
	}
	var state string
	if e := a.db.QueryRow("SELECT state FROM rights_claims WHERE id=1").Scan(&state); e != nil || state != "released" {
		t.Fatal(state, e)
	}
}
func TestRightsSMTPConfig(t *testing.T) {
	c := rightsSMTP{Addr: "smtp.example.test:587", Mode: "starttls", From: "runeamp@example.test", To: "admin@example.test", User: "runeamp", Password: "secret"}
	if e := c.validate(); e != nil {
		t.Fatal(e)
	}
	c.Mode = "plain"
	if c.validate() == nil {
		t.Fatal("accepted plaintext")
	}
	c.Mode = "tls"
	c.To = "admin@example.test\r\nBcc: other@example.test"
	if c.validate() == nil {
		t.Fatal("accepted header injection")
	}
}

func TestModArchiveOriginalVerification(t *testing.T) {
	raw := "original tracker module"
	hash := sha256.Sum256([]byte(raw))
	sha := hex.EncodeToString(hash[:])
	for _, fixture := range []struct {
		name, license, original string
		exact                   bool
	}{
		{"public domain", `<a href="https://creativecommons.org/licenses/publicdomain/">Public Domain license</a>`, raw, true},
		{"CC0", `<a href="https://creativecommons.org/publicdomain/zero/1.0/">CC0 license</a>`, raw, true},
		{"mismatch", `<a href="https://creativecommons.org/licenses/publicdomain/">Public Domain license</a>`, "different tracker bytes", false},
		{"archive only", `<a href="https://modarchive.org/index.php?terms-upload">Mod Archive Distribution license</a>`, raw, false},
		{"attribution", `<a href="https://creativecommons.org/licenses/by/3.0/">CC BY 3.0</a>`, raw, false},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			downloads := 0
			c := &http.Client{Transport: rightsTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host == "api.modarchive.org" {
					if r.URL.Path == "/downloads.php" {
						downloads++
						return archiveResponse(fixture.original), nil
					}
					return archiveResponse(`<modarchive><module><id>42</id><md5>abc</md5></module></modarchive>`), nil
				}
				if r.URL.Host == "modarchive.org" {
					return archiveResponse(licenseHTML(fixture.license)), nil
				}
				return nil, errors.New("unexpected host")
			})}
			hints := modArchiveLookupVerified(context.Background(), c, "fixture", "abc", sha, int64(len(raw)))
			if len(hints) != 1 || hints[0].Exact != fixture.exact {
				t.Fatal(hints)
			}
			if fixture.name == "archive only" || fixture.name == "attribution" {
				if downloads != 0 {
					t.Fatal("unnecessary download")
				}
			}
			if _, ok := automaticRight(Track{Name: "test.it"}, nil, hints); ok != fixture.exact {
				t.Fatal("automatic", hints)
			}
		})
	}
}

func TestModArchiveCCWithRegisteredArtist(t *testing.T) {
	raw := "original tracker module"
	sha := fmt.Sprintf("%x", sha256.Sum256([]byte(raw)))
	artist := `<h2><img src="artist.png"> Registered Artist(s):</h2><ul><li><a href="member.php?42">Artist</a></li></ul>`
	lic := `<a href="https://creativecommons.org/licenses/by-nc-sa/4.0/">Attribution Non-commercial Share Alike license</a>`
	for _, tc := range []struct {
		name, page, original string
		exact                bool
	}{
		{"exact", licenseHTML(lic) + artist, raw, true},
		{"no-author", licenseHTML(lic), raw, false},
		{"multiple-artists", licenseHTML(lic) + strings.Replace(artist, "</ul>", `<li><a href="member.php?43">Other</a></li></ul>`, 1), raw, false},
		{"wrong-bytes", licenseHTML(lic) + artist, "different tracker bytes", false},
		{"extra-condition", licenseHTML(lic+" not for redistribution") + artist, raw, false},
		{"two-licenses", licenseHTML(lic) + licenseHTML(lic) + artist, raw, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &http.Client{Transport: rightsTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host == "modarchive.org" {
					return archiveResponse(tc.page), nil
				}
				if r.URL.Path == "/downloads.php" {
					return archiveResponse(tc.original), nil
				}
				return archiveResponse(`<modarchive><module><id>42</id><md5>abc</md5></module></modarchive>`), nil
			})}
			h := modArchiveLookupVerified(context.Background(), c, "fixture", "abc", sha, int64(len(raw)))
			if len(h) != 1 || h[0].Exact != tc.exact {
				t.Fatal(h)
			}
			v, ok := automaticRight(Track{Name: "test.it"}, nil, h)
			if ok != tc.exact {
				t.Fatal(v, ok, h)
			}
			if ok && (v.License != "CC-BY-NC-SA-4.0" || v.Visibility != "private" || !strings.Contains(v.Credit, "Artist")) {
				t.Fatal(v)
			}
		})
	}
}

func TestModArchiveRealCardsAndOriginals(t *testing.T) {
	dir := os.Getenv("RUNEAMP_TEST_IT_LICENSE_FIXTURES")
	if dir == "" {
		t.Skip("optional downloaded pages and modules")
	}
	for _, tc := range []struct{ id, license, author string }{
		{"210408", "CC-BY-NC-SA-4.0", "Saga Musix"},
		{"192017", "CC0-1.0", "K. Jose"},
	} {
		b, e := os.ReadFile(filepath.Join(dir, tc.id+".it"))
		if e != nil {
			t.Fatal(e)
		}
		page, e := os.ReadFile(filepath.Join(dir, "modarchive-"+tc.id+".html"))
		if e != nil {
			t.Fatal(e)
		}
		sum := fmt.Sprintf("%x", sha256.Sum256(b))
		md := fmt.Sprintf("%x", md5.Sum(b))
		c := &http.Client{Transport: rightsTransport(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "modarchive.org" {
				return archiveResponse(string(page)), nil
			}
			if r.URL.Path == "/downloads.php" {
				return archiveResponse(string(b)), nil
			}
			return archiveResponse("<modarchive><module><id>" + tc.id + "</id><md5>" + md + "</md5></module></modarchive>"), nil
		})}
		h := modArchiveLookupVerified(context.Background(), c, "fixture", md, sum, int64(len(b)))
		if len(h) != 1 || !h[0].Exact || h[0].License != tc.license || h[0].Author != tc.author {
			t.Fatal(h)
		}
		tr := Track{Format: "it", Source: "music", Path: tc.id + ".it", Name: tc.id + ".it", Size: int64(len(b))}
		local := embeddedRightsCandidates(tr, bytes.NewReader(b))
		v, ok := automaticRight(tr, local, h)
		t.Logf("real %s: card %s by %s, embedded + card automatic=%v (%s)", tc.id, h[0].License, h[0].Author, ok, v.License)
		if ok {
			t.Fatal("conflicting or ambiguous embedded evidence accepted", local, h)
		}
	}
}
