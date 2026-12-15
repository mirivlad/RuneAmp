package main

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRightsLocalBeforeOnlineAndResume(t *testing.T) {
	a := providerApp(t)
	for _, name := range []string{"a.mod", "b.mod", "c.mod"} {
		if e := a.roots["music"].WriteFile(name, []byte(name), 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e := a.roots["music"].WriteFile("a.mod.license", []byte("SPDX-License-Identifier: CC0-1.0"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := a.scan(); e != nil {
		t.Fatal(e)
	}
	if e := a.prepareRightsSearchMode("retro", false, false); e != nil {
		t.Fatal(e)
	}
	var localCalls, onlineCalls atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	plan := &rightsLookupPlan{app: a, local: []rightsProvider{{ID: "fixture-local", Name: "fixture-local", Lookup: func(ctx context.Context, in rightsLookup) []archiveHint {
		localCalls.Add(1)
		return []archiveHint{{Provider: "fixture-local", Status: "identity", Author: "Artist"}}
	}}}, primary: []rightsProvider{{ID: "fixture-online", Name: "fixture-online", Lookup: func(ctx context.Context, in rightsLookup) []archiveHint {
		onlineCalls.Add(1)
		s, e := a.searchState()
		if e != nil || s.LocalPending != 0 || s.Applied != 1 || localCalls.Load() != 2 || s.OnlineTotal != 2 {
			t.Errorf("network started before local phase completed: %+v %v", s, e)
		}
		if len(in.Refs) != 1 || in.Refs[0].Provider != "fixture-local" {
			t.Errorf("local evidence not passed: %+v", in.Refs)
		}
		cancel()
		return []archiveHint{{Provider: "fixture-online", Status: "not-found"}}
	}}}}
	if e := a.runRightsSearchWithPlan(ctx, plan); e != nil {
		t.Fatal(e)
	}
	s, e := a.searchState()
	if e != nil || s.Applied != 1 || s.LocalPending != 0 || s.OnlinePending != 2 || onlineCalls.Load() != 1 {
		t.Fatal(s, e)
	}
	// Recreate the plan as on restart; already completed local rows survive.
	plan.primary[0].Lookup = func(ctx context.Context, in rightsLookup) []archiveHint {
		onlineCalls.Add(1)
		return []archiveHint{{Provider: "fixture-online", Status: "not-found"}}
	}
	if e = a.initRightsSearch(); e != nil {
		t.Fatal(e)
	}
	if e = a.runRightsSearchWithPlan(context.Background(), plan); e != nil {
		t.Fatal(e)
	}
	s, e = a.searchState()
	if e != nil || s.Pending != 0 || s.Applied != 1 || s.Missing != 2 || s.OnlineTotal != 2 || localCalls.Load() != 2 || onlineCalls.Load() != 3 {
		t.Fatal(s, e, localCalls.Load(), onlineCalls.Load())
	}
	var count int
	if e = a.db.QueryRow("SELECT count(*) FROM rights_search_local").Scan(&count); e != nil || count != 0 {
		t.Fatal(count, e)
	}
	// Local-only never invokes a configured online source; follow-up online
	// search must not be suppressed by a seven-day retry timestamp.
	if e = a.prepareRightsSearchMode("retro", true, true); e != nil {
		t.Fatal(e)
	}
	if e = a.runRightsSearchWithPlan(context.Background(), plan); e != nil {
		t.Fatal(e)
	}
	s, e = a.searchState()
	if e != nil || !s.LocalOnly || s.Pending != 0 || onlineCalls.Load() != 3 {
		t.Fatal(s, e)
	}
	if e = a.prepareRightsSearchMode("retro", false, false); e != nil {
		t.Fatal(e)
	}
	s, e = a.searchState()
	if e != nil || s.Pending != 2 {
		t.Fatal("local-only suppressed online follow-up", s, e)
	}
}

func TestRightsOnlineWaveParallelAndLinked(t *testing.T) {
	a := providerApp(t)
	started := make(chan string, 3)
	release := make(chan struct{})
	makeProvider := func(id string) rightsProvider {
		return rightsProvider{ID: id, Name: id, Lookup: func(ctx context.Context, in rightsLookup) []archiveHint {
			started <- id
			select {
			case <-release:
			case <-ctx.Done():
				return nil
			}
			return []archiveHint{{Provider: id, Status: "identity", Source: "https://example.test/" + id}}
		}}
	}
	plan := &rightsLookupPlan{app: a, primary: []rightsProvider{makeProvider("fixture-a"), makeProvider("fixture-b"), makeProvider("fixture-c")}}
	plan.linked = []rightsProvider{{ID: "fixture-linked", Name: "fixture-linked", Lookup: func(ctx context.Context, in rightsLookup) []archiveHint {
		if len(in.Refs) != 4 {
			t.Errorf("linked wave did not receive all prior evidence: %+v", in.Refs)
		}
		return []archiveHint{{Provider: "fixture-linked", Status: "review"}}
	}}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result := make(chan []archiveHint, 1)
	go func() {
		result <- plan.lookupOnline(ctx, rightsLookup{Track: Track{Format: "mod"}}, []archiveHint{{Provider: "fixture-local", Status: "identity"}})
	}()
	for i := 0; i < 3; i++ {
		select {
		case <-started:
		case <-time.After(time.Second):
			close(release)
			t.Fatal("independent providers ran sequentially")
		}
	}
	close(release)
	select {
	case h := <-result:
		if len(h) != 5 || h[0].Provider != "fixture-local" || h[1].Provider != "fixture-a" || h[4].Provider != "fixture-linked" {
			t.Fatal(h)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func TestRightsDomainLimiterIndependentClocks(t *testing.T) {
	type call struct {
		host string
		at   time.Time
	}
	calls := make(chan call, 4)
	tr := &rightsSearchTransport{base: rightsTransport(func(r *http.Request) (*http.Response, error) {
		calls <- call{r.URL.Hostname(), time.Now()}
		return archiveResponse("fixture"), nil
	})}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	request := func(host string) {
		defer wg.Done()
		req, _ := http.NewRequestWithContext(ctx, "GET", "https://"+host+"/", nil)
		r, e := tr.RoundTrip(req)
		if e != nil {
			t.Error(e)
			return
		}
		r.Body.Close()
	}
	// First starts the domain clock. Its sibling must wait; an unrelated
	// archive must not wait on that clock.
	wg.Add(1)
	go request("api.modarchive.org")
	first := <-calls
	wg.Add(2)
	go request("www.modarchive.org")
	go request("zxart.ee")
	second := <-calls
	third := <-calls
	wg.Wait()
	if second.host != "zxart.ee" || second.at.Sub(first.at) > 800*time.Millisecond {
		t.Fatal("unrelated domain blocked", first, second)
	}
	if third.host != "www.modarchive.org" || third.at.Sub(first.at) < time.Second {
		t.Fatal("shared domain interval ignored", first, third)
	}
	if rightsRequestGap("demozoo.org", "/") != 10*time.Second || rightsRequestGap("scene.org", "/") != 5*time.Second {
		t.Fatal("existing provider limits changed")
	}
}

// Optional physical-file benchmark: generated small modules and a
// synthetic catalog, no network or private library.
func TestRightsLocalThroughputFixture(t *testing.T) {
	if testing.Short() {
		t.Skip("throughput fixture")
	}
	a := providerApp(t)
	const n = 2500
	var payload strings.Builder
	for i := 0; i < n; i++ {
		name := fmt.Sprintf("song-%05d.mod", i)
		if e := a.roots["music"].WriteFile(name, []byte(name), 0600); e != nil {
			t.Fatal(e)
		}
		fmt.Fprintf(&payload, "%032x Protracker/Test/%s\n", i+1, name)
	}
	if e := a.scan(); e != nil {
		t.Fatal(e)
	}
	if _, e := a.importRightsCatalog(context.Background(), "modland", "modland", []byte(payload.String())); e != nil {
		t.Fatal(e)
	}
	t.Setenv("RUNEAMP_RIGHTS_DISABLED_PROVIDERS", "zxart,modarchive")
	if e := a.prepareRightsSearchMode("retro", true, true); e != nil {
		t.Fatal(e)
	}
	start := time.Now()
	if e := a.runRightsSearchStages(context.Background()); e != nil {
		t.Fatal(e)
	}
	s, e := a.searchState()
	if e != nil || s.Total != n || s.Pending != 0 {
		t.Fatal(s, e)
	}
	elapsed := time.Since(start)
	t.Logf("local physical file fixture: %d tracks in %s (%.1f tracks/s)", n, elapsed, float64(n)/elapsed.Seconds())
}

func TestRightsSourceBackoffIsDeferredNotFileError(t *testing.T) {
	a := providerApp(t)
	a.providerStats("amp-api", []archiveHint{{Provider: "AMP (карточки)", Status: "error"}})
	a.providerStats("botb", []archiveHint{{Provider: "Battle of the Bits", Status: "error"}})
	var called atomic.Int32
	plan := &rightsLookupPlan{app: a, primary: []rightsProvider{
		{ID: "amp-api", Name: "AMP (карточки)", Lookup: func(context.Context, rightsLookup) []archiveHint { called.Add(1); return nil }},
		{ID: "botb", Name: "Battle of the Bits", Lookup: func(context.Context, rightsLookup) []archiveHint { called.Add(1); return nil }},
	}}
	in := rightsLookup{Track: Track{Format: "mod"}}
	h := plan.lookupOnline(context.Background(), in, nil)
	if len(h) != 1 || h[0].Provider != "Battle of the Bits" || h[0].Status != "backoff" || called.Load() != 0 {
		t.Fatal(h, called.Load())
	}
	r := rightsSearchResult{ID: "deferred", External: h}
	classifyRightsResult(&r)
	if r.State != "deferred" {
		t.Fatal(r)
	}
	r.Error = "Файл недоступен"
	classifyRightsResult(&r)
	if r.State != "failed" {
		t.Fatal(r)
	}
	// A single rejected query must not disable subsequent BotB lookups.
	a.providerStats("botb", []archiveHint{{Provider: "Battle of the Bits", Status: "query-error"}})
	var until int64
	if e := a.db.QueryRow("SELECT blocked_until FROM rights_provider_stats WHERE provider='botb'").Scan(&until); e != nil || until != 0 {
		t.Fatal(until, e)
	}
	c := &http.Client{Transport: rightsTransport(func(*http.Request) (*http.Response, error) {
		r := archiveResponse("bad request")
		r.StatusCode = 400
		return r, nil
	})}
	h = botbRightsLookup(context.Background(), c, Track{Format: "mod", Name: "song.mod"})
	if len(h) != 1 || h[0].Status != "query-error" {
		t.Fatal(h)
	}
}

func TestRightsMigrateOldProviderFailures(t *testing.T) {
	a := providerApp(t)
	if _, e := a.db.Exec("INSERT INTO rights_search_queue(track_id,state) VALUES('remote','failed'),('file','failed')"); e != nil {
		t.Fatal(e)
	}
	for _, r := range []rightsSearchResult{
		{ID: "remote", State: "failed", External: []archiveHint{{Provider: "AMP", Status: "backoff"}}},
		{ID: "file", State: "failed", Error: "Файл недоступен"},
	} {
		if e := a.saveRightsSearchResult(&r, nil); e != nil {
			t.Fatal(e)
		}
	}
	if e := a.initRightsSearch(); e != nil {
		t.Fatal(e)
	}
	s, e := a.searchState()
	if e != nil || s.Deferred != 1 || s.Failed != 1 || s.Pending != 0 {
		t.Fatal(s, e)
	}
	var retry int64
	if e = a.db.QueryRow("SELECT retry FROM rights_search_results WHERE track_id='remote'").Scan(&retry); e != nil || retry != 0 {
		t.Fatal(retry, e)
	}
}
