package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRightsSearchQueue(t *testing.T) {
	a := setup(t)
	a.db.SetMaxOpenConns(1)
	for _, init := range []func() error{a.initRights, a.initClaims, a.initRightsSearch} {
		if e := init(); e != nil {
			t.Fatal(e)
		}
	}
	root := a.roots["music"]
	files := map[string]string{"exact.mp3": "exact", "ambiguous.mp3": "ambiguous", "missing.mp3": "missing", "manual.mp3": "manual", "known.mp3": "known", "original.pt3": "zx original", "copy.pt3": "zx original", "exact.mp3.license": "SPDX-License-Identifier: CC0-1.0", "ambiguous.license": "SPDX-License-Identifier: CC0-1.0", "manual.mp3.license": "SPDX-License-Identifier: CC0-1.0"}
	for name, b := range files {
		if e := root.WriteFile(name, []byte(b), 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e := a.scan(); e != nil {
		t.Fatal(e)
	}
	ids := map[string]string{}
	for id, v := range a.tracks {
		ids[v.Name] = id
	}
	if len(ids) != 7 {
		t.Fatal(ids)
	}
	if _, e := a.db.Exec("INSERT INTO publication_rights(track_id,license,evidence,visibility,sha256,credit) VALUES(?,'unknown','manual decision','private','',''),(?,'reserved','manual','private','','')", ids["manual.mp3"], ids["known.mp3"]); e != nil {
		t.Fatal(e)
	}
	rec := `{"id":42,"url":"https://zxart.ee/eng/music/test/","license":"CC-BY-3.0","author":"Test Author"}`
	if _, e := a.db.Exec("INSERT INTO zxart_catalog(id,record,hash) VALUES(42,?,?)", rec, fmt.Sprintf("%x", sha256.Sum256([]byte("zx original")))); e != nil {
		t.Fatal(e)
	}
	if e := a.prepareRightsSearch(); e != nil {
		t.Fatal(e)
	}
	s, e := a.searchState()
	if e != nil || s.Total != 6 || s.Pending != 6 {
		t.Fatal(s, e)
	}
	// Simulate process restart: state and queue persist, worker resumes.
	if e := a.initRightsSearch(); e != nil {
		t.Fatal(e)
	}
	a.resumeRightsSearch()
	deadline := time.Now().Add(5 * time.Second)
	for {
		a.rightsSearchMu.Lock()
		active := a.rightsSearchCancel != nil
		a.rightsSearchMu.Unlock()
		if !active {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("worker timeout")
		}
		time.Sleep(10 * time.Millisecond)
	}
	s, e = a.searchState()
	if e != nil || s.State != "done" || s.Applied != 3 || s.Review != 2 || s.Missing != 1 || s.Pending != 0 {
		t.Fatal(s, e)
	}
	c, e := a.publicationCatalog()
	if e != nil {
		t.Fatal(e)
	}
	if r := c.right(ids["exact.mp3"]); r.License != "CC0-1.0" || r.Visibility != "private" || r.Hash == "" {
		t.Fatal(r)
	}
	if r := c.right(ids["copy.pt3"]); r.License != "CC-BY-3.0" || !strings.Contains(r.Credit, "Test Author") || r.Visibility != "private" {
		t.Fatal(r)
	}
	if r := c.right(ids["manual.mp3"]); r.License != "unknown" || r.Evidence != "manual decision" {
		t.Fatal(r)
	}
	if c.right(ids["ambiguous.mp3"]).License != "unknown" {
		t.Fatal("ambiguous auto applied")
	}
	c.policy = "licensed"
	if c.allowed(ids["exact.mp3"]) {
		t.Fatal("automatically published")
	}
	w := httptest.NewRecorder()
	a.rightsSearchReview(w, httptest.NewRequest("GET", "/review", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "ambiguous.mp3") {
		t.Fatal(w.Code, w.Body.String())
	}
	if e := a.prepareRightsSearch(); e != nil {
		t.Fatal(e)
	}
	s, e = a.searchState()
	if e != nil || s.Total != 0 {
		t.Fatal("backoff ignored", s, e)
	}
	if _, e = a.db.Exec("UPDATE rights_search_results SET retry=0"); e != nil {
		t.Fatal(e)
	}
	if e = a.prepareRightsSearch(); e != nil {
		t.Fatal(e)
	}
	s, e = a.searchState()
	if e != nil || s.Total != 3 {
		t.Fatal("known tracks requeued", s, e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if e = a.runRightsSearch(ctx); e != nil {
		t.Fatal(e)
	}
	s, e = a.searchState()
	if e != nil || s.Pending != 3 {
		t.Fatal("cancel lost queue", s, e)
	}
}
func TestAutomaticRightsConservative(t *testing.T) {
	v := Track{Path: "song.pt3", Name: "song.pt3", Source: "music", Metadata: Metadata{Author: "Author"}}
	exact := licenseCandidate{License: "CC0-1.0", Source: "music/song.pt3.license", Text: "SPDX-License-Identifier: CC0-1.0"}
	if _, ok := automaticRight(v, []licenseCandidate{exact}, nil); !ok {
		t.Fatal("exact sidecar rejected")
	}
	for _, h := range []licenseCandidate{{License: "CC0-1.0", Source: "music/LICENSE", Text: exact.Text}, {License: "CC0-1.0", Source: exact.Source, Text: "Not licensed under CC0-1.0"}} {
		if _, ok := automaticRight(v, []licenseCandidate{h}, nil); ok {
			t.Fatal(h)
		}
	}
	for _, h := range []archiveHint{{Provider: "Mod Archive", License: "CC0-1.0", Source: "https://modarchive.org/test", Status: "candidate"}, {Provider: "ZX-Art", License: "CC-BY-4.0", Exact: true, Source: "https://zxart.ee/test", Status: "candidate"}, {Status: "archive-only"}} {
		if _, ok := automaticRight(v, nil, []archiveHint{h}); ok {
			t.Fatal(h)
		}
	}
	if _, ok := automaticRight(v, []licenseCandidate{exact}, []archiveHint{{License: "CC-BY-4.0", Exact: true, Status: "candidate", Source: "https://zxart.ee/test", Author: "Someone"}}); ok {
		t.Fatal("conflict accepted")
	}
	if explicitArchiveLicense("Not licensed under CC0-1.0", "CC0-1.0") {
		t.Fatal("prose accepted")
	}
}

func TestRightsSearchQueueLarge(t *testing.T) {
	a := setup(t)
	a.db.SetMaxOpenConns(1)
	for _, init := range []func() error{a.initRights, a.initRightsSearch} {
		if e := init(); e != nil {
			t.Fatal(e)
		}
	}
	for i := 0; i < 100000; i++ {
		id := fmt.Sprintf("%032x", i)
		formats := []string{"mod", "xm", "it", "s3m", "pt3", "ts", "ay", "ym", "sid", "mp3"}
		a.tracks[id] = Track{ID: id, Format: formats[i%len(formats)]}
	}
	start := time.Now()
	if e := a.prepareRightsSearch(); e != nil {
		t.Fatal(e)
	}
	s, e := a.searchState()
	if e != nil || s.Total != 100000 || s.Pending != 100000 {
		t.Fatal(s, e)
	}
	t.Logf("prepared 100000 physical IDs in %s", time.Since(start))
	start = time.Now()
	if e := a.prepareRightsSearchScope("retro"); e != nil {
		t.Fatal(e)
	}
	s, e = a.searchState()
	if e != nil || s.Total != 90000 || s.Pending != 90000 || s.Scope != "retro" {
		t.Fatal(s, e)
	}
	t.Logf("prepared 90000 retro physical IDs out of 100000 in %s", time.Since(start))
}

func TestRightsSearchPauseAndResume(t *testing.T) {
	a := setup(t)
	a.db.SetMaxOpenConns(1)
	for _, init := range []func() error{a.initRights, a.initRightsSearch} {
		if e := init(); e != nil {
			t.Fatal(e)
		}
	}
	// Hold external lookup so a paused worker must release without losing its item.
	if e := a.roots["music"].WriteFile("test.pt3", []byte("original"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := a.scan(); e != nil {
		t.Fatal(e)
	}
	a.rightsLookupMu.Lock()
	defer a.rightsLookupMu.Unlock()
	control := func(action string, code int) {
		w := httptest.NewRecorder()
		a.rightsSearchControl(w, httptest.NewRequest("POST", "/search", strings.NewReader(`{"action":"`+action+`"}`)))
		if w.Code != code {
			t.Fatal(action, w.Code, w.Body.String())
		}
	}
	waitStopped := func() {
		deadline := time.Now().Add(5 * time.Second)
		for {
			a.rightsSearchMu.Lock()
			active := a.rightsSearchCancel != nil
			a.rightsSearchMu.Unlock()
			if !active {
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("worker didn't stop")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	control("start", 200)
	control("start", 409)
	control("pause", 200)
	waitStopped()
	s, e := a.searchState()
	if e != nil || s.State != "paused" || s.Pending != 1 {
		t.Fatal(s, e)
	}
	a.resumeRightsSearch()
	a.rightsSearchMu.Lock()
	active := a.rightsSearchCancel != nil
	a.rightsSearchMu.Unlock()
	if active {
		t.Fatal("paused job resumed on startup")
	}
	control("resume", 200)
	control("cancel", 200)
	waitStopped()
	s, e = a.searchState()
	if e != nil || s.State != "cancelled" || s.Pending != 1 {
		t.Fatal(s, e)
	}
}

func TestAutomaticRightsTransportFailuresAreNotConflicts(t *testing.T) {
	tr := Track{Name: "test.it", Path: "test.it", Source: "music"}
	exact := archiveHint{Provider: "Mod Archive", License: "CC0-1.0", Exact: true, Status: "candidate", Source: "https://modarchive.org/test", Text: "Explicit grant"}
	for _, status := range []string{"error", "backoff", "query-error", "not-configured", "not-found", "identity"} {
		t.Run(status, func(t *testing.T) {
			hints := []archiveHint{exact, {Provider: "Other archive", Status: status}}
			v, ok := automaticRight(tr, nil, hints)
			if !ok || v.License != "CC0-1.0" || v.Visibility != "private" {
				t.Fatal(v, ok)
			}
			if _, ok := automaticRight(tr, nil, hints[1:]); ok {
				t.Fatal("failure without grant assigned rights")
			}
		})
	}
	for _, h := range []archiveHint{
		{Status: "candidate", License: "CC-BY-4.0"},
		{Status: "review"},
		{Status: "archive-only"},
		{Status: "candidate", License: "reserved"},
	} {
		if _, ok := automaticRight(tr, nil, []archiveHint{exact, h}); ok {
			t.Fatal("contradiction accepted", h)
		}
	}
	// A failure carrying an actual conflicting license is not an excuse
	// to disregard that license.
	if _, ok := automaticRight(tr, nil, []archiveHint{exact, {Status: "error", License: "reserved"}}); ok {
		t.Fatal("conflicting grant ignored")
	}
}
