package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDuplicateScanExactPossibleAndChangedFiles(t *testing.T) {
	a := setup(t)
	for _, x := range []struct{ source, path, data string }{
		{"music", "first.pt3", "abcdefgh01234567"}, {"uploads", "copy.ts", "abcdefgh01234567"},
		{"music", "different.pt3", "ABCDEFGH01234567"}, {"music", "different.mp3", "audio format"},
		{"music", "missing.pt3", "1234567890123456"}, {"music", "changed.pt3", "abcdefghijklmnop"},
		{"music", "unique.wav", "unique"},
	} {
		if e := a.roots[x.source].WriteFile(x.path, []byte(x.data), 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e := a.scan(); e != nil {
		t.Fatal(e)
	}
	first := trackID("music", "first.pt3")
	copyID := trackID("uploads", "copy.ts")
	different := trackID("music", "different.mp3")
	for _, id := range []string{first, different} {
		w := httptest.NewRecorder()
		a.updateMetadata(w, httptest.NewRequest("PATCH", "/api/admin/metadata", strings.NewReader(fmt.Sprintf(`{"ids":[%q],"fields":{"author":" Test Author ","title":"Test song"}}`, id))))
		if w.Code != 200 {
			t.Fatal(w.Body.String())
		}
	}
	if e := a.roots["music"].Remove("missing.pt3"); e != nil {
		t.Fatal(e)
	}
	if e := a.roots["music"].WriteFile("changed.pt3", []byte("different size"), 0600); e != nil {
		t.Fatal(e)
	}
	call := func(method string, h http.HandlerFunc) duplicateReport {
		w := httptest.NewRecorder()
		h(w, httptest.NewRequest(method, "/api/admin/duplicates", nil))
		var report duplicateReport
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &report) != nil {
			t.Fatal(w.Code, w.Body.String())
		}
		return report
	}
	if r := call("GET", a.duplicateStatus); r.State != "idle" {
		t.Fatal(r)
	}
	call("POST", a.duplicateStart)
	var result duplicateReport
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		result = call("GET", a.duplicateStatus)
		if result.State != "running" {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if result.State != "done" || result.Total != 7 || result.Candidates != 5 || result.Checked != 5 || result.Skipped != 2 {
		t.Fatal(result)
	}
	if len(result.Exact) != 1 || len(result.Exact[0].IDs) != 2 || result.Exact[0].Size != 16 || len(result.Exact[0].Label) != 64 {
		t.Fatal(result.Exact)
	}
	ids := strings.Join(result.Exact[0].IDs, ",")
	if !strings.Contains(ids, first) || !strings.Contains(ids, copyID) {
		t.Fatal(ids)
	}
	if len(result.Possible) != 1 || len(result.Possible[0].IDs) != 2 || !strings.Contains(strings.Join(result.Possible[0].IDs, ","), different) {
		t.Fatal(result.Possible)
	}
	for _, x := range []struct{ source, path, data string }{{"music", "first.pt3", "abcdefgh01234567"}, {"uploads", "copy.ts", "abcdefgh01234567"}, {"music", "different.pt3", "ABCDEFGH01234567"}} {
		b, e := a.roots[x.source].ReadFile(x.path)
		if e != nil || string(b) != x.data {
			t.Fatal("file modified", x.path, e)
		}
	}
}
func TestDuplicateCancelledAndLargeTagIndex(t *testing.T) {
	a := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	j := &duplicateJob{report: duplicateReport{State: "running"}, cancel: cancel}
	a.runDuplicateJob(ctx, j, []Track{{ID: "a"}})
	if j.snapshot().State != "cancelled" {
		t.Fatal(j.snapshot())
	}
	// Unique sizes need no file reads. The cross-format tag index remains linear.
	ts := make([]Track, 100000)
	for i := range ts {
		format := "pt3"
		if i%2 == 1 {
			format = "xm"
		}
		ts[i] = Track{ID: fmt.Sprint(i), Size: int64(i + 1), Format: format, Metadata: Metadata{Author: "Author", Title: fmt.Sprintf("Song %d", i/2)}}
	}
	ctx, cancel = context.WithCancel(context.Background())
	j = &duplicateJob{report: duplicateReport{State: "running", Total: len(ts)}, cancel: cancel}
	a.runDuplicateJob(ctx, j, ts)
	result := j.snapshot()
	if result.State != "done" || result.Candidates != 0 || result.Checked != 0 || len(result.Possible) != 50000 || len(result.Exact) != 0 {
		t.Fatal(result.State, result.Candidates, result.Checked, len(result.Possible), len(result.Exact))
	}
}
func TestDuplicateAdminOnly(t *testing.T) {
	a := setup(t)
	ac, e := newAccounts(a.db, "admin", "admin-secret")
	if e != nil {
		t.Fatal(e)
	}
	for _, handler := range []http.HandlerFunc{a.duplicateStatus, a.duplicateStart, a.duplicateCancel} {
		w := httptest.NewRecorder()
		ac.require("admin", handler)(w, httptest.NewRequest("GET", "/api/admin/duplicates", nil))
		if w.Code != 401 {
			t.Fatal(w.Code)
		}
	}
}
