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
			fmt.Fprint(w, `{"totalAmount":1,"start":0,"limit":200,"responseStatus":"success","responseData":{"author":[{"id":7,"title":"Different composer"}]}}`)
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

func TestZXArtReviewConfidence(t *testing.T) {
	a, tracks, _ := zxFixture(t)
	_ = a
	tr := tracks["Track title.pt3"]
	r := zxRecord{ID: 1, Title: "Track title", Author: "Composer", Type: "PT3", Filename: "Other.pt3", URL: "https://zxart.ee/music/1"}
	check := func(rs []zxRecord, level string, id int64) {
		t.Helper()
		got, n := zxConfidence(tr, rs)
		if got != level || n != id {
			t.Fatal(got, n, level, id)
		}
	}
	check([]zxRecord{r}, "tags", 1)
	second := r
	second.ID = 2
	check([]zxRecord{r, second}, "ambiguous", 0)
	second.Title = "Different"
	second.Author = "Different"
	second.Filename = "Track%20title.pt3"
	check([]zxRecord{r, second}, "tags", 1)
	check([]zxRecord{second}, "filename", 2)
	second.Filename = "Unrelated.pt3"
	check([]zxRecord{second}, "single", 2)
	check([]zxRecord{second, second}, "ambiguous", 0)
	check(make([]zxRecord, 8), "ambiguous", 0)
}
func TestZXArtBulkLegacySavedResults(t *testing.T) {
	a, tracks, _ := zxFixture(t)
	items := []zxReviewChoice{}
	for i, name := range []string{"Track title.pt3", "Other.pt3", "No metadata.pt3"} {
		tr := tracks[name]
		h, e := a.hashDuplicate(context.Background(), tr, make([]byte, 128<<10))
		if e != nil {
			t.Fatal(e)
		}
		r := zxRecord{ID: int64(i + 1), Title: "Canonical", Author: "New author", Filename: name, Type: "PT3", URL: "https://zxart.ee/music/1", Year: json.RawMessage("1998")}
		m := zxMatch{TrackID: tr.ID, Name: name, SHA: h, State: "proposed", Records: []zxRecord{r}}
		if i == 2 {
			r.ID = 9
			m.Records = append(m.Records, r)
		}
		raw, _ := json.Marshal(m)
		if _, e = a.db.Exec("INSERT INTO zxart_matches VALUES(?,?)", tr.ID, string(raw)); e != nil {
			t.Fatal(e)
		}
		items = append(items, zxReviewChoice{tr.ID, int64(i + 1)})
	}
	// Simulate records persisted by 0.14.0, with no new catalog lookup.
	w := httptest.NewRecorder()
	a.zxReview(w, httptest.NewRequest("GET", "/api/admin/zxart/review", nil))
	var review []zxReviewItem
	if e := json.Unmarshal(w.Body.Bytes(), &review); e != nil || len(review) != 3 {
		t.Fatal(w.Body.String(), e)
	}
	if _, e := a.db.Exec("INSERT INTO track_metadata VALUES(?,?,?)", items[0].ID, "author", "My author"); e != nil {
		t.Fatal(e)
	}
	result, e := a.zxApplyReview(context.Background(), items, "fill")
	if e != nil || result.Applied != 2 || result.Skipped != 1 {
		t.Fatal(result, e)
	}
	ts := []Track{tracks["Track title.pt3"], tracks["Other.pt3"], tracks["No metadata.pt3"]}
	if e = a.applyMetadata(ts); e != nil {
		t.Fatal(e)
	}
	if ts[0].Author != "My author" || ts[0].Year != "1998" || ts[1].MetadataOrigins["year"].Method != "bulk" || ts[2].Year != "" {
		t.Fatal(ts)
	}
	result, e = a.zxApplyReview(context.Background(), items, "force")
	if e != nil || result.Applied != 0 || result.Skipped != 3 {
		t.Fatal(result, e)
	}
}

func TestZXArtAutoTagsWithoutDownloads(t *testing.T) {
	a, tracks, _ := zxFixture(t)
	r := zxRecord{ID: 1, Title: "Track title", AuthorIDs: []int64{7}, Type: "PT3", Filename: "Track%20title.pt3", URL: "https://zxart.ee/music/1", Year: json.RawMessage("1998")}
	raw, _ := json.Marshal(r)
	if _, e := a.db.Exec("INSERT INTO zxart_authors VALUES(7,'Composer')"); e != nil {
		t.Fatal(e)
	}
	if _, e := a.db.Exec("INSERT INTO zxart_catalog(id,record) VALUES(1,?)", string(raw)); e != nil {
		t.Fatal(e)
	}
	s := zxStatus{State: "running", Phase: "matching", Mode: "fill", Verify: false, Total: len(tracks)}
	for _, x := range tracks {
		if _, e := a.db.Exec("INSERT INTO zxart_queue(id) VALUES(?)", x.ID); e != nil {
			t.Fatal(e)
		}
	}
	if e := a.processZX(context.Background(), &s, nil); e != nil {
		t.Fatal(e)
	}
	if s.Checked != 4 || s.Tagged != 3 || s.Proposed != 0 || s.Matched != 0 || s.Skipped != 1 {
		t.Fatal(s)
	}
	ts := []Track{tracks["Track title.pt3"], tracks["Other.pt3"], tracks["No metadata.pt3"]}
	if e := a.applyMetadata(ts); e != nil {
		t.Fatal(e)
	}
	for _, x := range ts {
		if x.Year != "1998" || x.MetadataOrigins["year"].Method != "tags" {
			t.Fatal(x)
		}
	}
}
