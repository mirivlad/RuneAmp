package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestCatalogTempOnDataDisk(t *testing.T) {
	a := providerApp(t)
	// A temporary filesystem distinct from the database directory is not used.
	t.Setenv("TMPDIR", t.TempDir())
	f, e := a.createCatalogTemp(197 << 20)
	if e != nil {
		t.Fatal(e)
	}
	if filepath.Dir(f.Name()) != filepath.Join(a.dataDir, "tmp") {
		t.Fatal(f.Name())
	}
	info, e := f.Stat()
	if e != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, e)
	}
	name := f.Name()
	closeCatalogTemp(f)
	if _, e = os.Stat(name); !os.IsNotExist(e) {
		t.Fatal("temporary file not removed", e)
	}
	if _, e = a.createCatalogTemp(demozooDumpMax + 1); e == nil || !strings.Contains(e.Error(), "512") {
		t.Fatal(e)
	}
	if e = catalogWriteError(&os.PathError{Op: "write", Path: "fixture", Err: syscall.ENOSPC}); !strings.Contains(e.Error(), "ENOSPC") {
		t.Fatal(e)
	}
	c := archiveClient()
	c.Transport = rightsTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, ContentLength: 8, Body: io.NopCloser(strings.NewReader("abc"))}, nil
	})
	if _, e = a.downloadDemozooDump(context.Background(), c); e == nil || !strings.Contains(e.Error(), "3 из 8") {
		t.Fatal(e)
	}
	entries, e := os.ReadDir(filepath.Join(a.dataDir, "tmp"))
	if e != nil || len(entries) != 0 {
		t.Fatal(entries, e)
	}
	c.Transport = rightsTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, ContentLength: 3, Body: io.NopCloser(strings.NewReader("abc"))}, nil
	})
	f, e = a.downloadDemozooDump(context.Background(), c)
	if e != nil {
		t.Fatal(e)
	}
	defer closeCatalogTemp(f)
	raw, e := os.ReadFile(f.Name())
	if e != nil || string(raw) != "abc" {
		t.Fatal(raw, e)
	}
}

func TestCatalogAutoRefreshSelection(t *testing.T) {
	a := providerApp(t)
	ctx := context.Background()
	set := func(id string, enabled bool) {
		w := httptest.NewRecorder()
		a.rightsProvidersView(w, httptest.NewRequest("PUT", "/providers", strings.NewReader(fmt.Sprintf(`{"id":%q,"enabled":%t}`, id, enabled))))
		if w.Code != 200 {
			t.Fatal(id, w.Code, w.Body.String())
		}
	}
	// No downloads for a new installation until selected; missing official
	// catalogs are selectable before they exist.
	w := httptest.NewRecorder()
	a.rightsProvidersView(w, httptest.NewRequest("GET", "/providers", nil))
	var providers []rightsProviderView
	if e := json.Unmarshal(w.Body.Bytes(), &providers); e != nil {
		t.Fatal(e)
	}
	for _, p := range providers {
		if p.Official && (!p.Available || p.Enabled || p.Count != 0) {
			t.Fatal(p)
		}
	}
	set("modland", true)
	set("demozoo", true)
	set("hvsc", true)
	set("scene", false)
	fixture := []byte("00002cf7031f0e9444753af14a3f79e1 Protracker/Artist/song.mod\n")
	if _, e := a.importRightsCatalog(ctx, "modland", "modland", fixture); e != nil {
		t.Fatal(e)
	}
	if _, e := a.importRightsCatalog(ctx, "hvsc", "stil", []byte("/MUSICIANS/A/Artist/song.sid\nCOMMENT: old\n")); e != nil {
		t.Fatal(e)
	}
	old := time.Now().Add(-8 * 24 * time.Hour).Unix()
	if _, e := a.db.Exec("UPDATE rights_catalog_state SET updated=? WHERE provider='hvsc'", old); e != nil {
		t.Fatal(e)
	}
	calls := []string{}
	refresh := func(ctx context.Context, id, kind string) (int, error) {
		calls = append(calls, id)
		if id == "demozoo" {
			return a.importRightsCatalog(ctx, id, kind, demoFixture(t, demoSQLFixture))
		}
		if id == "hvsc" {
			return 0, errors.New("fixture failure")
		}
		t.Fatalf("unexpected refresh %s", id)
		return 0, nil
	}
	if changed, e := a.refreshSelectedCatalogs(ctx, refresh); e != nil || !changed {
		t.Fatal(e)
	}
	if strings.Join(calls, ",") != "hvsc,demozoo" {
		t.Fatal(calls)
	}
	var updated int64
	var count int
	if e := a.db.QueryRow("SELECT updated,count FROM rights_catalog_state WHERE provider='hvsc'").Scan(&updated, &count); e != nil || updated != old || count != 1 {
		t.Fatal(updated, count, e)
	}
	calls = nil
	if changed, e := a.refreshSelectedCatalogs(ctx, refresh); e != nil || changed {
		t.Fatal(e)
	}
	if strings.Join(calls, ",") != "hvsc" {
		t.Fatal(calls)
	}
	// Disabled and explicitly suppressed providers do not trigger downloads.
	set("hvsc", false)
	set("scene", true)
	t.Setenv("RUNEAMP_RIGHTS_DISABLED_PROVIDERS", "scene")
	calls = nil
	if changed, e := a.refreshSelectedCatalogs(ctx, refresh); e != nil || changed || len(calls) != 0 {
		t.Fatal(calls, e)
	}
}

func TestCatalogRefreshFailureStatus(t *testing.T) {
	a := providerApp(t)
	// A cancellation avoids network and does not persist spurious failures.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := a.refreshOfficialCatalog(ctx, "demozoo", "demozoo-sql-gz"); e == nil {
		t.Fatal("cancelled refresh succeeded")
	}
	var n int
	if e := a.db.QueryRow("SELECT count(*) FROM rights_catalog_refresh").Scan(&n); e != nil || n != 0 {
		t.Fatal(n, e)
	}
	// Last failed attempt must be visible to operator, with old index fallback.
	if _, e := a.importRightsCatalog(context.Background(), "demozoo", "demozoo-sql-gz", demoFixture(t, demoSQLFixture)); e != nil {
		t.Fatal(e)
	}
	if _, e := a.db.Exec("INSERT INTO rights_catalog_refresh(provider,attempted,error) VALUES('demozoo',?,'HTTP 503')", time.Now().Unix()); e != nil {
		t.Fatal(e)
	}
	s, e := a.searchState()
	if e != nil || len(s.CatalogWarnings) != 1 || !strings.Contains(s.CatalogWarnings[0], "прежний каталог") {
		t.Fatal(s, e)
	}
}

func TestCatalogRefreshRequeuesUnknown(t *testing.T) {
	a := providerApp(t)
	ctx := context.Background()
	a.tracks = map[string]Track{"miss": {Format: "mod"}, "known": {Format: "mod"}, "audio": {Format: "mp3"}, "done": {Format: "mod"}}
	if _, e := a.db.Exec("UPDATE rights_search_scope SET scope='retro' WHERE id=1"); e != nil {
		t.Fatal(e)
	}
	if _, e := a.db.Exec("INSERT INTO publication_rights(track_id,license,evidence,visibility,sha256) VALUES('known','CC0-1.0','','private','')"); e != nil {
		t.Fatal(e)
	}
	if _, e := a.db.Exec("INSERT INTO rights_search_queue(track_id,state) VALUES('done','missing')"); e != nil {
		t.Fatal(e)
	}
	if e := a.requeueUnknownAfterCatalogRefresh(ctx); e != nil {
		t.Fatal(e)
	}
	s, e := a.searchState()
	if e != nil || s.Total != 2 || s.Pending != 1 || s.Missing != 1 {
		t.Fatal(s, e)
	}
}
