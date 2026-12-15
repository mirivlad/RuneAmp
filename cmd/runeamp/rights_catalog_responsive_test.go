package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Pause at the first committed batch, not inside a transaction. The old
// snapshot, authenticated requests and provider settings must remain usable.
func TestCatalogBatchKeepsActiveSnapshotReadable(t *testing.T) {
	a := providerApp(t)
	// Simulate a pre-0.16.4 catalog: no generation pointer.
	if _, e := a.db.Exec("INSERT INTO rights_catalog(provider,record_key,md5,source,display_author) VALUES('modland','legacy','00002cf7031f0e9444753af14a3f79e1','https://example.test/old','Old')"); e != nil {
		t.Fatal(e)
	}
	if _, e := a.db.Exec("INSERT INTO rights_catalog_state(provider,updated,count) VALUES('modland',1,1)"); e != nil {
		t.Fatal(e)
	}
	var payload strings.Builder
	for i := 0; i < catalogBatchSize+23; i++ {
		fmt.Fprintf(&payload, "%032x Protracker/New/song-%d.mod\n", i+1, i)
	}
	a.setCatalogJob(rightsCatalogJob{Provider: "modland", State: "indexing"})
	reached, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	base := a.withCatalogProgress(context.Background())
	sink := base.Value(catalogProgressKey{}).(catalogProgressSink)
	ctx := context.WithValue(base, catalogProgressKey{}, catalogProgressSink(func(fn func(*rightsCatalogJob)) {
		sink(fn)
		j := a.catalogJobState()
		if j.Phase == "indexing" && j.Count == catalogBatchSize {
			close(reached)
			<-release
		}
	}))
	go func() { _, e := a.importRightsCatalog(ctx, "modland", "modland", []byte(payload.String())); done <- e }()
	select {
	case <-reached:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("no batch progress")
	}
	checked := make(chan error, 1)
	go func() {
		w := httptest.NewRecorder()
		a.rightsProvidersView(w, httptest.NewRequest("GET", "/providers", nil))
		if w.Code != 200 {
			checked <- fmt.Errorf("providers: %d", w.Code)
			return
		}
		w = httptest.NewRecorder()
		a.rightsSearchControl(w, httptest.NewRequest("GET", "/search", nil))
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"count":1000`) {
			checked <- fmt.Errorf("progress: %d %s", w.Code, w.Body.String())
			return
		}
		h := a.catalogRightsLookup("modland", rightsLookup{MD5: "00002cf7031f0e9444753af14a3f79e1", Track: Track{Format: "mod"}})
		if len(h) != 1 || h[0].Author != "Old" {
			checked <- fmt.Errorf("old snapshot unavailable: %v", h)
			return
		}
		h = a.catalogRightsLookup("modland", rightsLookup{MD5: fmt.Sprintf("%032x", 1), Track: Track{Format: "mod"}})
		if len(h) != 1 || h[0].Status != "not-found" {
			checked <- fmt.Errorf("uncommitted snapshot exposed: %v", h)
			return
		}
		checked <- nil
	}()
	select {
	case e := <-checked:
		close(release)
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("DB readers blocked by indexing")
	}
	if e := <-done; e != nil {
		t.Fatal(e)
	}
	h := a.catalogRightsLookup("modland", rightsLookup{MD5: fmt.Sprintf("%032x", 1), Track: Track{Format: "mod"}})
	if len(h) != 1 || h[0].Author != "New" {
		t.Fatal(h)
	}
	var count int
	if e := a.db.QueryRow("SELECT count(*) FROM rights_catalog").Scan(&count); e != nil || count != catalogBatchSize+23 {
		t.Fatal(count, e)
	}
	// Invalid input after a whole batch: no partial publication or leaked rows.
	if _, e := a.importRightsCatalog(context.Background(), "modland", "modland", []byte(payload.String()+"broken\n")); e == nil {
		t.Fatal("invalid import accepted")
	}
	if e := a.db.QueryRow("SELECT count(*) FROM rights_catalog").Scan(&count); e != nil || count != catalogBatchSize+23 {
		t.Fatal(count, e)
	}
}

type progressFixtureReader struct {
	remaining int
	observe   func()
}

func (r *progressFixtureReader) Read(b []byte) (int, error) {
	if r.remaining == 0 {
		return 0, io.EOF
	}
	if r.observe != nil {
		r.observe()
		r.observe = nil
	}
	n := min(len(b), r.remaining)
	for i := 0; i < n; i++ {
		b[i] = 'x'
	}
	r.remaining -= n
	return n, nil
}
func TestCatalogDownloadProgressReportsRealBytes(t *testing.T) {
	a := providerApp(t)
	a.setCatalogJob(rightsCatalogJob{Provider: "modland", State: "downloading"})
	ctx := a.withCatalogProgress(context.Background())
	const length = 9000
	c := archiveClient()
	c.Transport = rightsTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, ContentLength: length, Body: io.NopCloser(&progressFixtureReader{remaining: length, observe: func() {
			j := a.catalogJobState()
			if j.TotalBytes != length || j.Bytes != 0 {
				t.Errorf("before download: %+v", j)
			}
		}})}, nil
	})
	b, e := archiveGet(ctx, c, "https://ftp.modland.com/pub/documents/allmods_md5.zip", length)
	if e != nil || len(b) != length {
		t.Fatal(len(b), e)
	}
	j := a.catalogJobState()
	if j.Bytes != length || j.TotalBytes != length || j.Started == 0 || j.Updated == 0 {
		t.Fatal(j)
	}
}
