package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func testArchiveZIP(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for n, v := range files {
		f, e := z.Create(n)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = f.Write([]byte(v)); e != nil {
			t.Fatal(e)
		}
	}
	if e := z.Close(); e != nil {
		t.Fatal(e)
	}
	return b.Bytes()
}
func TestLiveSceneRelease(t *testing.T) {
	raw := "original module bytes"
	sum := sha256.Sum256([]byte(raw))
	in := rightsLookup{Track: Track{Format: "mod", Path: "Song.mod", Size: int64(len(raw)), Metadata: Metadata{Title: "Song", Author: "Artist"}}, SHA: hex.EncodeToString(sum[:]), Refs: []archiveHint{{Source: "https://files.scene.org/view/music/artist/song.zip"}}}
	z := testArchiveZIP(t, map[string]string{"song.mod": raw, "README.TXT": "This music is licensed CC-BY-NC-4.0", "unrelated.exe": "CC0-1.0"})
	calls := 0
	c := &http.Client{Transport: rightsTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		switch r.URL.Host {
		case "files.scene.org":
			if r.URL.Path != "/api/search/" || r.URL.Query().Get("q") != "\"Song.mod\"" {
				t.Fatal(r.URL)
			}
			return archiveResponse(`{"success":true,"files":[{"filename":"Song.mod","fullPath":"/music/artist/Song.mod","size":21},{"filename":"Song.mod","fullPath":"/../private/Song.mod","size":21}]}`), nil
		case "archive.scene.org":
			if strings.HasSuffix(r.URL.Path, ".zip") {
				return archiveResponse(string(z)), nil
			}
			if r.URL.Path != "/pub/music/artist/Song.mod" {
				t.Fatal(r.URL)
			}
			return archiveResponse(raw), nil
		}
		t.Fatal("unexpected request", r.URL)
		return nil, nil
	})}
	h := sceneRightsLookup(context.Background(), c, in)
	if len(h) != 2 || h[0].Status != "identity" || h[1].Status != "review" || h[1].License != "CC-BY-NC-4.0" || h[1].Exact || calls != 3 {
		t.Fatal(h, calls)
	}
	if _, ok := automaticRight(in.Track, nil, h); ok {
		t.Fatal("release notes granted rights")
	}
	in.SHA = strings.Repeat("a", 64)
	if h := sceneReadmeHints(context.Background(), z, in, "https://files.scene.org/view/music/artist/song.zip"); len(h) != 0 {
		t.Fatal("unmatched release accepted", h)
	}
}
func TestDemozooDirectAndLinkedSources(t *testing.T) {
	tr := Track{Format: "sid", Path: "Song.sid", Metadata: Metadata{Title: "Song", Author: "Artist"}}
	calls := 0
	c := &http.Client{Transport: rightsTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "demozoo.org" || r.Header.Get("Authorization") != "Api-Key fixture-key" {
			t.Fatal("wrong origin or credentials")
		}
		switch r.URL.Path {
		case "/api/v1/productions/":
			if r.URL.Query().Get("title") != "Song" || r.URL.Query().Get("supertype") != "music" {
				t.Fatal(r.URL)
			}
			return archiveResponse(`{"count":2,"results":[{"id":42,"title":"Song","supertype":"music","author_nicks":[{"name":"Artist","releaser":{"id":9,"name":"Artist","is_group":false}}]},{"id":43,"title":"Song","supertype":"music","author_nicks":[{"name":"Other"}]}]}`), nil
		case "/api/v1/productions/42/":
			return archiveResponse(`{"id":42,"title":"Song","external_links":[{"url":"https://csdb.dk/sid/?id=123"},{"url":"https://amp.dascene.net/module/345"}],"download_links":[{"url":"https://files.scene.org/view/music/artist/song.zip"},{"url":"https://sndh.atari.org/music/example.sndh"}]}`), nil
		case "/api/v1/releasers/9/":
			return archiveResponse(`{"id":9,"external_links":[{"url":"https://artist.example.org/music"},{"url":"https://amp.dascene.net/composer/99/"},{"url":"javascript:alert(1)"}]}`), nil
		}
		t.Fatal(r.URL)
		return nil, nil
	})}
	h := demoRightsLookup(context.Background(), c, "fixture-key", tr)
	if len(h) != 7 || calls != 3 {
		t.Fatal(h, calls)
	}
	for _, x := range h {
		if x.Exact || x.License != "" {
			t.Fatal(x)
		}
	}
	in := rightsLookup{Track: tr, Refs: h}
	c = &http.Client{Transport: rightsTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "csdb.dk" || r.URL.Path != "/webservice/" || r.URL.Query().Get("id") != "123" || r.URL.Query().Get("type") != "sid" || r.URL.Query().Get("depth") != "1" || r.Header.Get("Authorization") != "" {
			t.Fatal(r.URL)
		}
		return archiveResponse(`<CSDbData><SID><ID>123</ID><Name>Song</Name><HVSCPath>/MUSICIANS/A/Artist/Song.sid</HVSCPath></SID></CSDbData>`), nil
	})}
	result := csdbRightsLookup(context.Background(), c, in)
	if len(result) != 1 || result[0].Status != "identity" || !strings.Contains(result[0].Text, "MUSICIANS") {
		t.Fatal(result)
	}
	tr.Format = "mod"
	in.Track = tr
	c = &http.Client{Transport: rightsTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "amp.dascene.net" || !(r.URL.Path == "/module/345" || r.URL.Path == "/composer/99") {
			t.Fatal(r.URL)
		}
		return archiveResponse(`<html><table><tr><th>Module</th><th>Composer</th><th>Format</th></tr><tr><td>Song</td><td>Artist</td><td>MOD</td></tr></table><footer>All rights reserved</footer></html>`), nil
	})}
	result = ampRightsLookup(context.Background(), c, in)
	if len(result) != 2 || result[0].Status != "identity" || result[0].License != "" {
		t.Fatal(result)
	}
}
func TestNativeAMPandSNDH(t *testing.T) {
	a := providerApp(t)
	ctx := context.Background()
	amp := `<table><tr><td>Module</td><td>Composer</td><td>Format</td></tr><tr><td><a href="/module/123">MOD.Song</a></td><td>Artist</td><td>MOD</td></tr></table>`
	n, e := a.importRightsCatalog(ctx, "amp", "amp-html", []byte(amp))
	if e != nil || n != 1 {
		t.Fatal(n, e)
	}
	tr := Track{Format: "mod", Path: "Song.mod", Metadata: Metadata{Title: "Song", Author: "Artist"}}
	h := a.catalogRightsLookup("amp", rightsLookup{Track: tr})
	if len(h) != 1 || h[0].Source != "https://amp.dascene.net/module/123" || h[0].Exact || h[0].Status != "identity" {
		t.Fatal(h)
	}
	z := testArchiveZIP(t, map[string]string{"SNDH/Artist/Song.sndh": "fixture sndh", "SNDH/Artist/Other.snd": "other", "README.TXT": "CC0-1.0"})
	n, e = a.importRightsCatalog(ctx, "sndh", "sndh-zip", z)
	if e != nil || n != 2 {
		t.Fatal(n, e)
	}
	tr.Format = "ym"
	tr.Path = "Song.ym"
	h = a.catalogRightsLookup("sndh", rightsLookup{Track: tr})
	if len(h) != 1 || h[0].Status != "identity" || h[0].Exact || h[0].License != "" {
		t.Fatal(h)
	}
}
func testAuthorResponse(status int, media, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {media}}, Body: io.NopCloser(strings.NewReader(body))}
}
func TestAuthorWebsiteAnalysis(t *testing.T) {
	for _, s := range []string{"127.0.0.1", "10.0.0.1", "172.16.0.1", "192.168.1.1", "169.254.169.254", "100.64.0.1", "::1", "fc00::1", "fe80::1", "::ffff:127.0.0.1", "198.18.0.1", "192.0.2.1"} {
		if publicAuthorIP(netip.MustParseAddr(s)) {
			t.Fatal("private IP accepted", s)
		}
	}
	for _, s := range []string{"https://localhost/a", "https://127.0.0.1/a", "https://[::1]/a", "http://artist.example.org/a", "https://artist.example.org:8080/a", "https://user:pass@artist.example.org/a", "https://artist.example.org/a?token=x", "https://host.local/a"} {
		if _, ok := authorPageURL(s); ok {
			t.Fatal("unsafe URL accepted", s)
		}
	}
	for _, s := range []string{"8.8.8.8", "2606:4700:4700::1111"} {
		if !publicAuthorIP(netip.MustParseAddr(s)) {
			t.Fatal("public IP refused", s)
		}
	}
	robots := "User-agent: *\nDisallow: /private/\nAllow: /private/music$\n"
	if authorRobotsAllowed(robots, "/private/a") || !authorRobotsAllowed(robots, "/private/music") || !authorRobotsAllowed(robots, "/music") {
		t.Fatal("robots matching")
	}
	site := authorSite{Author: "Artist", URL: "https://artist.example.org/music"}
	calls := 0
	c := &http.Client{Transport: rightsTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "artist.example.org" || r.Header.Get("Authorization") != "" {
			t.Fatal(r.URL)
		}
		if r.URL.Path == "/robots.txt" {
			return testAuthorResponse(200, "text/plain", robots), nil
		}
		if r.URL.Path == "/music" {
			return testAuthorResponse(200, "text/html", `<html><head><script>CC0-1.0</script></head><body><main><p>My music: <a rel="license" href="https://creativecommons.org/licenses/by-nc/4.0/">CC BY-NC</a>. Noncommercial use only.</p><p>You may redistribute this music with attribution.</p></main><footer><p>All rights reserved, CC0-1.0</p></footer></body></html>`), nil
		}
		t.Fatal(r.URL)
		return nil, nil
	})}
	h := analyzeAuthorSite(context.Background(), c, site)
	if calls != 2 || len(h) < 2 {
		t.Fatal(h, calls)
	}
	found := false
	for _, x := range h {
		if x.Exact || x.Status != "review" || strings.Contains(x.Text, "CC0-1.0") {
			t.Fatal(x)
		}
		if x.License == "CC-BY-NC-4.0" {
			found = true
		}
	}
	if !found {
		t.Fatal(h)
	}
	if _, ok := automaticRight(Track{}, nil, h); ok {
		t.Fatal("site text granted rights automatically")
	}
	calls = 0
	site.URL = "https://artist.example.org/private/a"
	h = analyzeAuthorSite(context.Background(), c, site)
	if calls != 1 || len(h) != 1 || !strings.Contains(h[0].Text, "robots.txt") {
		t.Fatal(h, calls)
	}
}
func TestAuthorSiteRegistryAndCachedLookup(t *testing.T) {
	a := providerApp(t)
	body := `{"author":"Artist","url":"https://artist.example.org/music"}`
	w := httptest.NewRecorder()
	a.authorSitesAPI(w, httptest.NewRequest("POST", "/sites", strings.NewReader(body)))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "artist.example.org") {
		t.Fatal(w.Code, w.Body.String())
	}
	key := "author-page:v1:" + rightsDigest("Artist\x00https://artist.example.org/music")
	_ = a.rightsArchiveCached(key, func() []archiveHint {
		return []archiveHint{{Provider: "Сайты авторов", Source: "https://artist.example.org/music", License: "CC-BY-4.0", Status: "review", Text: "My music is CC-BY-4.0", Author: "Artist"}}
	})
	for i := 0; i < 2; i++ {
		h := a.authorSitesLookup(context.Background(), rightsLookup{Track: Track{Metadata: Metadata{Author: "artist", Title: fmt.Sprint(i)}}})
		if len(h) != 1 || h[0].License != "CC-BY-4.0" || h[0].Exact {
			t.Fatal(h)
		}
	}
	w = httptest.NewRecorder()
	a.authorSitesAPI(w, httptest.NewRequest("POST", "/sites", strings.NewReader(`{"author":"Artist","url":"https://192.168.1.1/music"}`)))
	if w.Code != 400 {
		t.Fatal(w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	a.authorSitesAPI(w, httptest.NewRequest("DELETE", "/sites", strings.NewReader(`{"id":1}`)))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "\"items\":[]") {
		t.Fatal(w.Code, w.Body.String())
	}
}
