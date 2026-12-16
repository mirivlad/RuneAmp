package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func providerApp(t *testing.T) *App {
	t.Helper()
	a := setup(t)
	a.db.SetMaxOpenConns(1)
	for _, init := range []func() error{a.initRights, a.initRightsSearch} {
		if e := init(); e != nil {
			t.Fatal(e)
		}
	}
	t.Setenv("RUNEAMP_SEARXNG_URL", "")
	t.Setenv("RUNEAMP_MODARCHIVE_API_KEY", "")
	t.Setenv("RUNEAMP_RIGHTS_BOTB", "")
	t.Setenv("RUNEAMP_RIGHTS_DISABLED_PROVIDERS", "")
	return a
}
func TestRightsCatalogImportAndLookup(t *testing.T) {
	a := providerApp(t)
	ctx := context.Background()
	md5 := "00002cf7031f0e9444753af14a3f79e1"
	modland := md5 + " Protracker/Cybarite/blues jive.mod\n"
	var compressed bytes.Buffer
	z := zip.NewWriter(&compressed)
	f, e := z.Create("allmods_md5.txt")
	if e != nil {
		t.Fatal(e)
	}
	_, _ = f.Write([]byte(modland))
	if e = z.Close(); e != nil {
		t.Fatal(e)
	}
	if n, e := a.importRightsCatalog(ctx, "modland", "modland", compressed.Bytes()); e != nil || n != 1 {
		t.Fatal(n, e)
	}
	tr := Track{Path: "renamed.mod", Name: "renamed.mod", Format: "mod"}
	h := a.catalogRightsLookup("modland", rightsLookup{Track: tr, MD5: md5})
	if len(h) != 1 || h[0].Status != "identity" || h[0].Author != "Cybarite" || h[0].Exact || h[0].License != "" || !strings.Contains(h[0].Source, "blues%20jive.mod") {
		t.Fatal(h)
	}
	if _, ok := automaticRight(tr, nil, h); ok {
		t.Fatal("archive presence granted license")
	}
	if n, e := a.importRightsCatalog(ctx, "modland", "modland", []byte(modland+"bad row\n")); e == nil {
		t.Fatal("partial import committed", n)
	}
	if h := a.catalogRightsLookup("modland", rightsLookup{Track: tr, MD5: md5}); h[0].Status != "identity" {
		t.Fatal("rollback lost old catalog", h)
	}
	sha := strings.Repeat("a", 64)
	jsonl := fmt.Sprintf(`{"sha256":%q,"filename":"renamed.mod","title":"Blues Jive","author":"Cybarite","format":"mod","url":"https://example.test/work","license":"CC-BY-4.0","evidence":"Author's release note declares CC-BY-4.0"}`, sha)
	if n, e := a.importRightsCatalog(ctx, "scene", "jsonl", []byte(jsonl)); e != nil || n != 1 {
		t.Fatal(n, e)
	}
	h = a.catalogRightsLookup("scene", rightsLookup{Track: tr, SHA: sha})
	if len(h) != 1 || h[0].Status != "candidate" || h[0].License != "CC-BY-4.0" || h[0].Exact {
		t.Fatal(h)
	}
	if _, ok := automaticRight(tr, nil, h); ok {
		t.Fatal("imported catalog granted rights without review")
	}
	if _, e = a.importRightsCatalog(ctx, "scene", "jsonl", []byte(strings.Replace(jsonl, "https://example.test/work", "javascript:alert(1)", 1))); e == nil {
		t.Fatal("unsafe link accepted")
	}
	if _, e = a.importRightsCatalog(ctx, "scene", "jsonl", []byte(jsonl+" trailing")); e == nil {
		t.Fatal("trailing data accepted")
	}
	if _, e = a.importRightsCatalog(ctx, "scene", "jsonl", []byte(strings.Replace(jsonl, "\"license\"", "\"exact\"", 1))); e == nil {
		t.Fatal("unknown field accepted")
	}
	stil := "# STIL fixture\n/MUSICIANS/A/Author/My_Song.sid\n   NAME: Title\nCOMMENT: This composition has a CC0-1.0 notice.\n\n/MUSICIANS/B/Other/My_Song.sid\nCOMMENT: different work\n"
	if n, e := a.importRightsCatalog(ctx, "hvsc", "stil", []byte(stil)); e != nil || n != 2 {
		t.Fatal(n, e)
	}
	sid := Track{Path: "HVSC_85/MUSICIANS/A/Author/My_Song.sid", Format: "sid", Name: "My_Song.sid"}
	h = a.catalogRightsLookup("hvsc", rightsLookup{Track: sid})
	if len(h) != 1 || h[0].License != "CC0-1.0" || h[0].Exact || !strings.Contains(h[0].Text, "По пути HVSC") {
		t.Fatal(h)
	}
	sid.Path = "other/My_Song.sid"
	if h := a.catalogRightsLookup("hvsc", rightsLookup{Track: sid}); h[0].Status != "not-found" {
		t.Fatal("bare SID filename matched STIL", h)
	}
}

func TestRightsProviderWebAndBackoff(t *testing.T) {
	a := providerApp(t)
	ctx := context.Background()
	tr := Track{Format: "mod", Path: "private/path/song.mod", Name: "song.mod", Metadata: Metadata{Title: "Song", Author: "Artist"}}
	calls := 0
	c := &http.Client{Transport: rightsTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "search.example.test" || r.URL.Path != "/search" || r.URL.Query().Get("format") != "json" || strings.Contains(r.URL.Query().Get("q"), "private/path") || !strings.Contains(r.URL.Query().Get("q"), "\"Artist\"") {
			t.Fatal(r.URL)
		}
		return archiveResponse(`{"results":[{"url":"https://artist.example.test/song","title":"Song by Artist","content":"CC-BY-4.0"},{"url":"javascript:alert(1)","title":"bad"},{"url":"https://user:pass@bad.example.test/","title":"bad"}]}`), nil
	})}
	t.Setenv("RUNEAMP_SEARXNG_URL", "https://search.example.test/")
	t.Setenv("RUNEAMP_RIGHTS_DISABLED_PROVIDERS", "zxart,modarchive")
	in := rightsLookup{Track: tr, SHA: strings.Repeat("a", 64), MD5: strings.Repeat("b", 32)}
	h := a.lookupRightsProviders(ctx, c, newZXClient(), in)
	if len(h) != 1 || h[0].License != "CC-BY-4.0" || h[0].Exact || h[0].Status != "review" {
		t.Fatal(h)
	}
	if _, ok := automaticRight(tr, nil, h); ok {
		t.Fatal("search snippet granted rights")
	}
	_ = a.lookupRightsProviders(ctx, c, newZXClient(), in)
	if calls != 1 {
		t.Fatal("cache miss", calls)
	}
	a.providerStats("searxng", []archiveHint{{Provider: "SearXNG", Status: "error"}})
	h = a.lookupRightsProviders(ctx, c, newZXClient(), in)
	if len(h) != 1 || h[0].Status != "backoff" || calls != 1 {
		t.Fatal("backoff ignored", h, calls)
	}
	w := httptest.NewRecorder()
	a.rightsProvidersView(w, httptest.NewRequest("GET", "/providers", nil))
	var rows []rightsProviderView
	if e := json.Unmarshal(w.Body.Bytes(), &rows); e != nil {
		t.Fatal(e)
	}
	for _, v := range rows {
		if v.ID == "searxng" {
			if v.Lookups != 3 || v.Matches != 2 || v.Candidates != 2 || v.Errors != 1 || v.Backoff <= time.Now().Unix() {
				t.Fatal(v)
			}
		}
	}
	w = httptest.NewRecorder()
	a.rightsProvidersView(w, httptest.NewRequest("PUT", "/providers", strings.NewReader(`{"id":"searxng","enabled":false}`)))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if h = a.lookupRightsProviders(ctx, c, newZXClient(), in); len(h) != 0 {
		t.Fatal("disabled provider still runs", h)
	}
}
func TestBattleOfBitsProvider(t *testing.T) {
	tr := Track{Format: "nsf", Name: "ffipls.nsf", Path: "ffipls.nsf", Metadata: Metadata{Title: "ffipls", Author: "HertzDevil"}}
	c := &http.Client{Transport: rightsTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "battleofthebits.com" || r.URL.Path != "/api/v1/entry/search/ffipls/0/10" {
			t.Fatal(r.URL)
		}
		return archiveResponse(`[{"id":"12345","title":"ffipls.nsf","format_token":"nsf","authors_display":"HertzDevil","profile_url":"https://battleofthebits.com/arena/Entry/ffipls.nsf/12345/"},{"id":"12346","title":"ffipls.nsf","format_token":"nsf","authors_display":"Other","profile_url":"https://battleofthebits.com/arena/Entry/ffipls.nsf/12346/"}]`), nil
	})}
	h := botbRightsLookup(context.Background(), c, tr)
	if len(h) != 1 || h[0].Status != "identity" || h[0].Exact || h[0].Author != "HertzDevil" {
		t.Fatal(h)
	}
}
func TestAuthorRightsAndRecheck(t *testing.T) {
	a := providerApp(t)
	g := `{"author":"Fixture","format":"pt3","license":"CC-BY-NC-4.0","source":"https://author.example.test/music","evidence":"Noncommercial distribution of the specified PT3 works."}`
	w := httptest.NewRecorder()
	a.rightsAuthorGrants(w, httptest.NewRequest("POST", "/author-grants", strings.NewReader(g)))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	tr := Track{ID: strings.Repeat("a", 32), Format: "pt3", Metadata: Metadata{Author: "fixture"}}
	h := a.authorRightsLookup(rightsLookup{Track: tr})
	if len(h) != 1 || h[0].Status != "candidate" || h[0].License != "CC-BY-NC-4.0" || h[0].Exact {
		t.Fatal(h)
	}
	if _, ok := automaticRight(tr, nil, h); ok {
		t.Fatal("alias alone granted rights")
	}
	a.tracks[tr.ID] = tr
	if e := a.prepareRightsSearchOptions("retro", false); e != nil {
		t.Fatal(e)
	}
	res := rightsSearchResult{ID: tr.ID, State: "missing", Hash: strings.Repeat("a", 64), Format: "pt3", Updated: time.Now().Unix()}
	if e := a.saveRightsSearchResult(&res, nil); e != nil {
		t.Fatal(e)
	}
	if e := a.prepareRightsSearchOptions("retro", false); e != nil {
		t.Fatal(e)
	}
	if s, e := a.searchState(); e != nil || s.Total != 0 {
		t.Fatal(s, e)
	}
	if e := a.prepareRightsSearchOptions("retro", true); e != nil {
		t.Fatal(e)
	}
	if s, e := a.searchState(); e != nil || s.Total != 1 {
		t.Fatal(s, e)
	}
}
func TestRightsModlandRealSnapshot(t *testing.T) {
	file := os.Getenv("RUNEAMP_TEST_MODLAND_SNAPSHOT")
	if file == "" {
		t.Skip("optional live catalog")
	}
	a := providerApp(t)
	raw, e := os.ReadFile(file)
	if e != nil {
		t.Fatal(e)
	}
	start := time.Now()
	n, e := a.importRightsCatalog(context.Background(), "modland", "modland", raw)
	if e != nil || n < 100000 {
		t.Fatal(n, e)
	}
	t.Logf("imported %d actual rows in %s", n, time.Since(start))
	// Exercise real checksum lookups; use actual index values, not assumed contents.
	rows, e := a.db.Query("SELECT md5 FROM rights_catalog WHERE provider=(SELECT storage FROM rights_catalog_active WHERE provider='modland') LIMIT 1000")
	if e != nil {
		t.Fatal(e)
	}
	keys := []string{}
	for rows.Next() {
		var key string
		if e = rows.Scan(&key); e != nil {
			t.Fatal(e)
		}
		keys = append(keys, key)
	}
	rows.Close()
	start = time.Now()
	for _, key := range keys {
		h := a.catalogRightsLookup("modland", rightsLookup{MD5: key, Track: Track{Format: "mod"}})
		if len(h) == 0 || h[0].Status == "error" || h[0].Status == "not-found" {
			t.Fatal(key, h)
		}
	}
	t.Logf("1000 real MD5 lookups in %s", time.Since(start))
}

func TestBattleOfBitsOversizeIsQuerySpecific(t *testing.T) {
	a := providerApp(t)
	calls := 0
	c := &http.Client{Transport: rightsTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			resp := archiveResponse("")
			resp.ContentLength = 3 << 20
			return resp, nil
		}
		return archiveResponse(`[{"id":"12345","title":"ffipls","format_token":"nsf","authors_display":"HertzDevil","datetime":"2014-02-10 02:20:17","profile_url":"https://battleofthebits.com/arena/Entry/ffipls.nsf/12345/"}]`), nil
	})}
	tr := Track{Format: "nsf", Name: "ffipls.nsf"}
	h := botbRightsLookup(context.Background(), c, tr)
	if len(h) != 1 || h[0].Status != "query-error" {
		t.Fatal(h)
	}
	a.providerStats("botb", h)
	var until int64
	if e := a.db.QueryRow("SELECT blocked_until FROM rights_provider_stats WHERE provider='botb'").Scan(&until); e != nil || until != 0 {
		t.Fatal(until, e)
	}
	h = botbRightsLookup(context.Background(), c, tr)
	if len(h) != 1 || h[0].Status != "identity" || h[0].Exact || h[0].License != "" || !strings.Contains(h[0].Text, "2014-02-10") {
		t.Fatal(h)
	}
}

// Optional integration test against the public Battle of the Bits API. The
// API supplies identity only: a metadata match does not establish a license.
func TestBattleOfBitsLiveIdentity(t *testing.T) {
	if os.Getenv("RUNEAMP_TEST_BOTB_LIVE") != "1" {
		t.Skip("optional live BotB integration")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	tr := Track{Format: "nsf", Name: "ffipls.nsf", Path: "ffipls.nsf", Metadata: Metadata{Title: "ffipls", Author: "HertzDevil"}}
	hints := botbRightsLookup(ctx, archiveClient(), tr)
	if len(hints) != 1 || hints[0].Status != "identity" || hints[0].Author != "HertzDevil" || hints[0].Exact || hints[0].License != "" || !strings.Contains(hints[0].Source, "/12345/") {
		t.Fatalf("unexpected live BotB result: %+v", hints)
	}
	if _, ok := automaticRight(tr, nil, hints); ok {
		t.Fatal("metadata-only result must not grant rights")
	}
	t.Logf("live API identity: %s (%s)", hints[0].Source, hints[0].Text)
}

func TestBattleOfBitsSanitizesSearchOnly(t *testing.T) {
	for _, tc := range []struct{ title, query string }{{"a?bc", "a bc"}, {"100% pure", "100 pure"}, {"hey#there", "hey there"}} {
		t.Run(tc.title, func(t *testing.T) {
			tr := Track{Format: "nsf", Name: tc.title + ".nsf", Metadata: Metadata{Title: tc.title}}
			c := &http.Client{Transport: rightsTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != "/api/v1/entry/search/"+tc.query+"/0/10" {
					t.Fatalf("unexpected query %s", r.URL.Path)
				}
				body, _ := json.Marshal([]map[string]string{{"id": "12345", "title": tc.title + ".nsf", "format_token": "nsf", "profile_url": "https://battleofthebits.com/arena/Entry/song/12345/"}, {"id": "12346", "title": tc.query + ".nsf", "format_token": "nsf", "profile_url": "https://battleofthebits.com/arena/Entry/song/12346/"}})
				return archiveResponse(string(body)), nil
			})}
			hints := botbRightsLookup(context.Background(), c, tr)
			if len(hints) != 1 || hints[0].Status != "identity" || !strings.Contains(hints[0].Source, "/12345/") {
				t.Fatal(hints)
			}
		})
	}
}
