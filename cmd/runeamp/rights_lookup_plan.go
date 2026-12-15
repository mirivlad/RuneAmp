package main

import (
	"context"
	"database/sql"
	"net/http"
	"sync"
	"time"
)

// Provider configuration is stable during a job. Load it once rather than
// scanning settings and rebuilding closures for every physical file.
type rightsLookupPlan struct {
	app                               *App
	local, primary, linked, discovery []rightsProvider
	counts                            map[string]int
	stats                             map[string]rightsLocalStats
}

func (a *App) newRightsLookupPlan(c *http.Client, zc *zxClient) *rightsLookupPlan {
	plan := &rightsLookupPlan{app: a, counts: map[string]int{}}
	if rows, e := a.db.Query("SELECT provider,count FROM rights_catalog_state"); e == nil {
		for rows.Next() {
			var id string
			var n int
			if rows.Scan(&id, &n) == nil {
				plan.counts[id] = n
			}
		}
		rows.Close()
	}
	for _, p := range a.rightsProviderList(c, zc) {
		if !p.Enabled {
			continue
		}
		if p.Local {
			plan.local = append(plan.local, p)
			continue
		}
		if p.ID == "zxart" {
			plan.local = append(plan.local, rightsProvider{ID: "zxart-local", Name: "ZX-Art", Enabled: true, Local: true, Lookup: func(ctx context.Context, in rightsLookup) []archiveHint {
				return a.zxArchiveLookup(ctx, nil, in.SHA)
			}})
		}
		switch p.ID {
		case "scene-api", "csdb-api", "amp-api":
			plan.linked = append(plan.linked, p)
		case "searxng":
			plan.discovery = append(plan.discovery, p)
		default:
			plan.primary = append(plan.primary, p)
		}
	}
	// When no online Demozoo query can produce new references, linked
	// providers already have everything they need from the local phase.
	hasDemo := false
	for _, p := range plan.primary {
		if p.ID == "demozoo-api" {
			hasDemo = true
		}
	}
	if !hasDemo {
		plan.primary = append(plan.primary, plan.linked...)
		plan.linked = nil
	}
	return plan
}
func (p *rightsLookupPlan) hasOnline(format string) bool {
	for _, group := range [][]rightsProvider{p.primary, p.linked, p.discovery} {
		for _, v := range group {
			if applicableRightsProvider(v.ID, format) {
				return true
			}
		}
	}
	return false
}
func applicableRightsProvider(id, format string) bool {
	family := formatInfo(format).Family
	if id == "modarchive" || id == "amp-api" {
		return family == "tracker"
	}
	if id == "hvsc" {
		return format == "sid"
	}
	return true
}
func enrichRightsAuthor(in *rightsLookup, hints []archiveHint) {
	if in.Track.Author != "" {
		return
	}
	names := map[string]string{}
	for _, h := range hints {
		if h.Author != "" {
			names[rightsKey(h.Author)] = h.Author
		}
	}
	if len(names) == 1 {
		for _, name := range names {
			in.Track.Author = name
		}
	}
}
func (p *rightsLookupPlan) lookupLocal(ctx context.Context, in rightsLookup) (rightsLookup, []archiveHint) {
	out := []archiveHint{}
	for _, provider := range p.local {
		if ctx.Err() != nil {
			break
		}
		if !applicableRightsProvider(provider.ID, in.Track.Format) {
			continue
		}
		if officialCatalogFormats[provider.ID] != "" && p.counts[provider.ID] == 0 {
			out = append(out, archiveHint{Provider: provider.Name, Status: "error", Text: "Локальный каталог ещё не загружен"})
			continue
		}
		in.Refs = out
		hints := provider.Lookup(ctx, in)
		out = append(out, hints...)
		if provider.ID != "zxart-local" {
			p.recordLocalStats(provider.ID, hints)
		}
		if provider.ID == "modland" {
			enrichRightsAuthor(&in, hints)
		}
	}
	in.Refs = out
	return in, out
}

// Independent providers use an immutable snapshot of the prior wave's
// references. Results are joined in configured order, not completion order.
func (p *rightsLookupPlan) wave(ctx context.Context, providers []rightsProvider, in rightsLookup) []archiveHint {
	results := make([][]archiveHint, len(providers))
	var wg sync.WaitGroup
	for i, provider := range providers {
		if !applicableRightsProvider(provider.ID, in.Track.Format) || ctx.Err() != nil {
			continue
		}
		wg.Add(1)
		go func(i int, v rightsProvider) {
			defer wg.Done()
			if !rightsProviderHasReferences(v.ID, in) {
				return
			}
			var until int64
			if p.app.db.QueryRowContext(ctx, "SELECT blocked_until FROM rights_provider_stats WHERE provider=?", v.ID).Scan(&until) == nil && until > time.Now().Unix() {
				results[i] = []archiveHint{{Provider: v.Name, Status: "backoff", Text: "Временная пауза после ошибки источника"}}
				return
			}
			hints := v.Lookup(ctx, in)
			if ctx.Err() == nil {
				p.app.providerStats(v.ID, hints)
				results[i] = hints
			}
		}(i, provider)
	}
	wg.Wait()
	out := []archiveHint{}
	for _, h := range results {
		out = append(out, h...)
	}
	return out
}
func (p *rightsLookupPlan) lookupOnline(ctx context.Context, in rightsLookup, local []archiveHint) []archiveHint {
	out := append([]archiveHint(nil), local...)
	in.Refs = out
	var first, linked []archiveHint
	var demo, independent []rightsProvider
	for _, v := range p.primary {
		if v.ID == "demozoo-api" {
			demo = append(demo, v)
		} else {
			independent = append(independent, v)
		}
	}
	chained := len(demo) > 0 && len(p.linked) > 0
	if chained {
		var wg sync.WaitGroup
		wg.Add(2)
		var other, demoHints []archiveHint
		go func() { defer wg.Done(); other = p.wave(ctx, independent, in) }()
		go func() {
			defer wg.Done()
			demoHints = p.wave(ctx, demo, in)
			withRefs := in
			withRefs.Refs = append(append([]archiveHint(nil), in.Refs...), demoHints...)
			if ctx.Err() == nil {
				linked = p.wave(ctx, p.linked, withRefs)
			}
		}()
		wg.Wait()
		first = append(other, demoHints...)
	} else {
		first = p.wave(ctx, p.primary, in)
	}
	// A successful online ZX-Art lookup supersedes its local identity/not-found
	// hints. Preserve all other local evidence, including conflicting grants.
	zxOnline := false
	for _, h := range first {
		if h.Provider == "ZX-Art" && (h.Status == "identity" || h.Status == "candidate" || h.Status == "review") {
			zxOnline = true
			break
		}
	}
	if zxOnline {
		kept := out[:0]
		for _, h := range out {
			if h.Provider != "ZX-Art" || h.Status == "candidate" || h.Status == "review" {
				kept = append(kept, h)
			}
		}
		out = kept
	}
	out = append(out, first...)
	in.Refs = out
	// CSDb, AMP and Scene.org can consume links from Demozoo and the local
	// catalogs. They are independent once those references are available.
	if chained {
		out = append(out, linked...)
	} else if _, ok := automaticRight(in.Track, nil, out); !ok && ctx.Err() == nil {
		out = append(out, p.wave(ctx, p.linked, in)...)
	}
	in.Refs = out
	if _, ok := automaticRight(in.Track, nil, out); !ok && ctx.Err() == nil {
		out = append(out, p.wave(ctx, p.discovery, in)...)
	}
	return out
}

type rightsLocalStats struct{ lookups, found, candidates, failed int }

func (p *rightsLookupPlan) recordLocalStats(id string, hints []archiveHint) {
	if p.stats == nil {
		p.stats = map[string]rightsLocalStats{}
	}
	v := p.stats[id]
	v.lookups++
	found, candidate, failed := false, false, false
	for _, h := range hints {
		switch h.Status {
		case "candidate", "review":
			candidate = true
			found = true
		case "identity", "search-hit", "archive-only", "no-license":
			found = true
		case "error":
			failed = true
		}
	}
	if found {
		v.found++
	}
	if candidate {
		v.candidates++
	}
	if failed {
		v.failed++
	}
	p.stats[id] = v
}
func (p *rightsLookupPlan) flushLocalStats(tx *sql.Tx) error {
	now := time.Now().Unix()
	for id, v := range p.stats {
		_, e := tx.Exec(`INSERT INTO rights_provider_stats(provider,lookups,matches,candidates,errors,last_attempt,blocked_until) VALUES(?,?,?,?,?,?,0)
  ON CONFLICT(provider) DO UPDATE SET lookups=lookups+excluded.lookups,matches=matches+excluded.matches,candidates=candidates+excluded.candidates,errors=errors+excluded.errors,last_attempt=excluded.last_attempt`, id, v.lookups, v.found, v.candidates, v.failed, now)
		if e != nil {
			return e
		}
	}
	p.stats = nil
	return nil
}

func rightsProviderHasReferences(id string, in rightsLookup) bool {
	if id != "csdb-api" && id != "amp-api" {
		return true
	}
	for _, h := range archiveReferences(in.Refs) {
		if id == "csdb-api" {
			_, n := csdbReference(h.Source)
			if n > 0 {
				return true
			}
		}
		if id == "amp-api" {
			kind, n := ampReference(h.Source)
			if n > 0 && (kind != "composer" || in.Track.Author != "" && rightsKey(h.Author) == rightsKey(in.Track.Author)) {
				return true
			}
		}
	}
	return false
}
