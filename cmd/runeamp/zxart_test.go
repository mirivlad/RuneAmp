package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func zxFixture(t *testing.T) (*App, map[string]Track, []byte) {
	t.Helper()
	a := setup(t)
	b := bytes.Repeat([]byte{' '}, 203)
	copy(b, []byte("ProTracker 3.5 compilation of "))
	copy(b[30:], []byte("Track title"))
	copy(b[62:], []byte(" by "))
	copy(b[66:], []byte("Composer"))
	b[98] = 32
	for name, data := range map[string][]byte{"Track title.pt3": b, "Other.pt3": append(bytes.Clone(b), 1), "No metadata.pt3": append(bytes.Clone(b), 2), "Unknown.sid": []byte("PSIDtest")} {
		if e := a.roots["music"].WriteFile(name, data, 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e := a.scan(); e != nil {
		t.Fatal(e)
	}
	out := map[string]Track{}
	for _, x := range a.tracks {
		out[x.Name] = x
	}
	return a, out, b
}
func zxTestClient(t *testing.T, b []byte, requests *int) *zxClient {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*requests++
		switch {
		case strings.HasPrefix(r.URL.Path, "/file/id:1/"):
			w.Write(b)
		case strings.Contains(r.URL.Path, "export:author"):
			fmt.Fprint(w, `{"totalAmount":1,"start":0,"limit":200,"responseStatus":"success","responseData":{"author":[{"id":7,"title":"Composer"}]}}`)
		case strings.Contains(r.URL.Path, "export:zxMusic"):
			fmt.Fprint(w, `{"totalAmount":1,"start":0,"limit":200,"responseStatus":"success","responseData":{"zxMusic":[{"id":1,"title":"Track title","internalTitle":"Track title","url":"https://zxart.ee/music/1","originalUrl":"https://zxart.ee/file/id:1/filename:track.pt3","originalFileName":"Track%20title.pt3","type":"PT3","year":1998,"authorIds":[7]}]}}`)
		default:
			t.Errorf("unexpected request: %s", r.URL)
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	return &zxClient{client: srv.Client(), origin: srv.URL}
}
func TestZXArtJobMatchingAndPersistence(t *testing.T) {
	a, tracks, b := zxFixture(t)
	count := 0
	c := zxTestClient(t, b, &count)
	s := zxStatus{State: "running", Phase: "authors", Mode: "fill", Verify: true, Total: len(tracks)}
	for _, x := range tracks {
		if _, e := a.db.Exec("INSERT INTO zxart_queue(id) VALUES(?)", x.ID); e != nil {
			t.Fatal(e)
		}
	}
	if e := a.zxSave(s); e != nil {
		t.Fatal(e)
	}
	// Manual fields win, even against a hash-confirmed match.
	id := tracks["Track title.pt3"].ID
	if _, e := a.db.Exec("INSERT INTO track_metadata VALUES(?,?,?)", id, "author", "My author"); e != nil {
		t.Fatal(e)
	}
	if e := a.processZX(context.Background(), &s, c); e != nil {
		t.Fatal(e)
	}
	if s.Checked != 4 || s.Matched != 1 || s.Proposed != 2 || s.Skipped != 1 || count != 3 {
		t.Fatal(s, count)
	}
	ts := []Track{tracks["Track title.pt3"], tracks["Other.pt3"]}
	if e := a.applyMetadata(ts); e != nil {
		t.Fatal(e)
	}
	if ts[0].Year != "1998" || ts[0].Author != "My author" || ts[0].MetadataOrigins["year"].Method != "sha256" || ts[1].Year != "" {
		t.Fatal(ts)
	}
	raw, e := a.roots["music"].ReadFile("Track title.pt3")
	if e != nil || !bytes.Equal(raw, b) {
		t.Fatal("original modified")
	}
	// Simulate restart: committed progress remains; interrupted state is paused.
	if e := a.initZX(); e != nil {
		t.Fatal(e)
	}
	rest, e := a.zxState()
	if e != nil || rest.State != "paused" || rest.Checked != 4 {
		t.Fatal(rest, e)
	}
	if e := a.processZX(context.Background(), &rest, c); e != nil || count != 3 || rest.Checked != 4 {
		t.Fatal(rest, e, count)
	}
	// Explicit review approval is differentiated from a hash match.
	w := httptest.NewRecorder()
	a.zxApprove(w, httptest.NewRequest("POST", "/api/admin/zxart/approve", strings.NewReader(fmt.Sprintf(`{"id":%q,"sourceID":1,"mode":"fill"}`, tracks["Other.pt3"].ID))))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	ts = []Track{tracks["Other.pt3"]}
	if e := a.applyMetadata(ts); e != nil || ts[0].Year != "1998" || ts[0].MetadataOrigins["year"].Method != "manual" {
		t.Fatal(ts, e)
	}
	// Manual reset removes the imported field and restores header value.
	w = httptest.NewRecorder()
	a.updateMetadata(w, httptest.NewRequest("PATCH", "/api/admin/metadata", strings.NewReader(fmt.Sprintf(`{"ids":[%q],"fields":{"year":null}}`, id))))
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	ts = []Track{tracks["Track title.pt3"]}
	if e := a.applyMetadata(ts); e != nil || ts[0].Year != "" {
		t.Fatal(ts, e)
	}
}
func TestZXArtModesAndSafeURLs(t *testing.T) {
	a, tracks, _ := zxFixture(t)
	tr := tracks["Track title.pt3"]
	r := zxRecord{ID: 1, Title: "Canonical", Author: "ZX author", URL: "https://zxart.ee/music/1", Year: json.RawMessage(`"1999"`)}
	run := func(mode string) {
		tx, e := a.db.Begin()
		if e != nil {
			t.Fatal(e)
		}
		defer tx.Rollback()
		if e = zxApply(tx, tr, r, strings.Repeat("a", 64), mode, "sha256"); e != nil {
			t.Fatal(e)
		}
		if e = tx.Commit(); e != nil {
			t.Fatal(e)
		}
	}
	get := func() Track {
		ts := []Track{tr}
		if e := a.applyMetadata(ts); e != nil {
			t.Fatal(e)
		}
		return ts[0]
	}
	run("fill")
	if x := get(); x.Year != "1999" || x.Title != "Track title" {
		t.Fatal(x)
	}
	r.Year = json.RawMessage("2000")
	run("update")
	if x := get(); x.Year != "2000" || x.Author != "Composer" {
		t.Fatal(x)
	}
	if _, e := a.db.Exec("INSERT INTO track_metadata VALUES(?,?,?)", tr.ID, "author", "Manual"); e != nil {
		t.Fatal(e)
	}
	run("force")
	if x := get(); x.Author != "ZX author" || x.Title != "Canonical" {
		t.Fatal(x)
	}
	for _, u := range []string{"http://zxart.ee/file/id:1", "https://zxart.ee.evil.test/file/id:1", "https://zxart.ee@127.0.0.1/file/id:1", "https://zxart.ee:8080/file/id:1", "https://zxart.ee/api/"} {
		if zxURL(u, true) {
			t.Fatal("unsafe URL", u)
		}
	}
}
func TestZXArtCancellationAndCheckpoint(t *testing.T) {
	a, _, _ := zxFixture(t)
	s := zxStatus{State: "running", Phase: "authors", Mode: "fill"}
	if e := a.zxSave(s); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c := newZXClient()
	c.last = time.Now()
	a.runZX(ctx, s, c)
	result, e := a.zxState()
	if e != nil || result.State != "paused" || result.AuthorOffset != 0 {
		t.Fatal(result, e)
	}
}

func TestZXArtChangedFileInvalidation(t *testing.T) {
	a, tracks, b := zxFixture(t)
	tr := tracks["Track title.pt3"]
	hash, e := a.hashDuplicate(context.Background(), tr, make([]byte, 128<<10))
	if e != nil {
		t.Fatal(e)
	}
	tx, e := a.db.Begin()
	if e != nil {
		t.Fatal(e)
	}
	r := zxRecord{ID: 1, URL: "https://zxart.ee/music/1", Year: json.RawMessage("1998")}
	if e = zxApply(tx, tr, r, hash, "fill", "sha256"); e != nil {
		tx.Rollback()
		t.Fatal(e)
	}
	if e = tx.Commit(); e != nil {
		t.Fatal(e)
	}
	if _, e = a.db.Exec("INSERT INTO track_metadata VALUES(?,?,?)", tr.ID, "author", "manual"); e != nil {
		t.Fatal(e)
	}
	if e = a.scan(); e != nil {
		t.Fatal(e)
	}
	get := func() Track {
		a.mu.RLock()
		v := a.tracks[tr.ID]
		a.mu.RUnlock()
		ts := []Track{v}
		if e = a.applyMetadata(ts); e != nil {
			t.Fatal(e)
		}
		return ts[0]
	}
	if v := get(); v.Year != "1998" {
		t.Fatal(v)
	}
	b[len(b)-1] ^= 1
	if e = a.roots["music"].WriteFile(tr.Path, b, 0600); e != nil {
		t.Fatal(e)
	}
	if e = a.scan(); e != nil {
		t.Fatal(e)
	}
	if v := get(); v.Year != "" || v.Author != "manual" || len(v.MetadataOrigins) != 0 {
		t.Fatal(v)
	}
}
