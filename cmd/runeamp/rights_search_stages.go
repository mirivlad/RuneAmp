package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

type rightsStageRate struct {
	phase     string
	started   time.Time
	remaining int
}

func (a *App) startRightsStage(phase string, n int) {
	a.rightsSearchRateMu.Lock()
	a.rightsSearchRate = rightsStageRate{phase, time.Now(), n}
	a.rightsSearchRateMu.Unlock()
}
func (a *App) fillRightsSearchRate(s *rightsSearchStatus) {
	a.rightsSearchRateMu.Lock()
	m := a.rightsSearchRate
	a.rightsSearchRateMu.Unlock()
	if m.phase != s.Phase {
		return
	}
	remaining := s.LocalPending
	if s.Phase == "online" {
		remaining = s.OnlinePending
	}
	elapsed := time.Since(m.started).Seconds()
	done := m.remaining - remaining
	if elapsed >= 2 && done > 0 {
		s.Rate = float64(done) / elapsed
		s.ETA = int64(float64(remaining)/s.Rate + 0.5)
	}
}

type rightsLocalWork struct {
	Result      rightsSearchResult `json:"result"`
	Track       Track              `json:"track"`
	MD5         string             `json:"md5"`
	Identity    string             `json:"identity"`
	GrantAuthor string             `json:"grantAuthor"`
	Modified    int64              `json:"modified"`
}

func rightsStageIdentity(t Track) string {
	return rightsDigest(fmt.Sprintf("%s\x00%s\x00%s\x00%d\x00%s\x00%s\x00%s", t.Source, t.Path, t.Format, t.Size, t.Name, t.Title, t.Author))
}
func (a *App) resetStagedRightsSearch(ctx context.Context) error {
	tx, e := a.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, "UPDATE rights_search_queue SET state='pending' WHERE state='online'"); e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, "DELETE FROM rights_search_local"); e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, "UPDATE rights_search_options SET online_total=0 WHERE id=1"); e != nil {
		return e
	}
	return tx.Commit()
}
func (a *App) rightsStageIDs(ctx context.Context, state string, limit int) ([]string, error) {
	rows, e := a.db.QueryContext(ctx, "SELECT track_id FROM rights_search_queue WHERE state=? ORDER BY track_id LIMIT ?", state, limit)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if e = rows.Scan(&id); e != nil {
			return nil, e
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
func (a *App) rightsTrackKnown(ctx context.Context, id string) (bool, error) {
	var lic string
	e := a.db.QueryRowContext(ctx, "SELECT license FROM publication_rights WHERE track_id=?", id).Scan(&lic)
	if errors.Is(e, sql.ErrNoRows) {
		return false, nil
	}
	return lic != "" && lic != "unknown", e
}
func (a *App) prepareLocalRightsWork(ctx context.Context, id string, plan *rightsLookupPlan, cache map[string]*licenseCandidate) rightsLocalWork {
	w := rightsLocalWork{Result: rightsSearchResult{ID: id, State: "missing", Updated: time.Now().Unix()}}
	t, f, e := a.get(id)
	if e != nil {
		w.Result.State = "failed"
		w.Result.Error = "Файл недоступен"
		return w
	}
	w.Track = t
	w.Result.Name = t.Name
	w.Result.Format = t.Format
	st, e := f.Stat()
	if e != nil {
		f.Close()
		w.Result.State = "failed"
		w.Result.Error = e.Error()
		return w
	}
	w.Modified = st.ModTime().UnixNano()
	w.Result.Local = a.localRightsCandidates(t, cache)
	ts := []Track{t}
	if a.applyMetadata(ts) == nil {
		t = ts[0]
	}
	w.Identity = rightsStageIdentity(t)
	w.GrantAuthor = t.Author
	w.Result.LookupKey = w.Identity
	w.Result.Hash, w.MD5, e = rightsFileHashes(ctx, t, f)
	if e != nil {
		w.Result.State = "failed"
		w.Result.Error = e.Error()
		return w
	}
	if formatInfo(t.Format).Family != "audio" {
		// Preserve the established per-file sidecar shortcut. Otherwise all
		// selected local indexes and the structured ZX-Art cache are consulted.
		if _, ok := automaticRight(t, w.Result.Local, nil); !ok || hasITWorkDeclaration(t, w.Result.Local) {
			in, h := plan.lookupLocal(ctx, rightsLookup{Track: t, SHA: w.Result.Hash, MD5: w.MD5})
			t = in.Track
			w.Result.External = h
		}
	}
	// Trusted manifests also cover ordinary audio; an explicit sidecar
	// must not conceal a conflicting administrator-approved manifest.
	if formatInfo(t.Format).Family == "audio" || len(w.Result.External) == 0 {
		for _, provider := range plan.local {
			if provider.ID == "trusted-manifest" {
				hints := provider.Lookup(ctx, rightsLookup{Track: t, SHA: w.Result.Hash, MD5: w.MD5})
				w.Result.External = append(w.Result.External, hints...)
				plan.recordLocalStats(provider.ID, hints)
				break
			}
		}
	}
	w.Track = t
	classifyRightsResult(&w.Result)
	return w
}
func (w *rightsLocalWork) grantTrack() Track { t := w.Track; t.Author = w.GrantAuthor; return t }
func classifyRightsResult(r *rightsSearchResult) {
	if r.Error != "" {
		r.State = "failed"
		return
	}
	r.State = "missing"
	if len(r.Local) > 0 || hasReviewHint(r.External) {
		r.State = "review"
	} else if hasFailedHint(r.External) {
		r.State = "deferred"
	}
}
func (a *App) saveStagedRightsWork(tx *sql.Tx, w rightsLocalWork) error {
	raw, e := json.Marshal(w)
	if e != nil {
		return e
	}
	if _, e = tx.Exec("INSERT INTO rights_search_local(track_id,payload) VALUES(?,?) ON CONFLICT(track_id) DO UPDATE SET payload=excluded.payload", w.Result.ID, string(raw)); e != nil {
		return e
	}
	_, e = tx.Exec("UPDATE rights_search_queue SET state='online' WHERE track_id=?", w.Result.ID)
	return e
}
func (a *App) skipRightsTrack(tx *sql.Tx, id string) error {
	if _, e := tx.Exec("UPDATE rights_search_queue SET state='skipped' WHERE track_id=?", id); e != nil {
		return e
	}
	_, e := tx.Exec("DELETE FROM rights_search_local WHERE track_id=?", id)
	return e
}

// Auto-application still validates the current physical file and current
// local declaration under scanMu, and never overwrites a manual decision.
func (a *App) finishRightsWork(ctx context.Context, w *rightsLocalWork, localOnly bool) error {
	res := &w.Result
	t := w.grantTrack()
	v, auto := automaticRight(t, res.Local, res.External)
	if res.State == "failed" {
		auto = false
	}
	if !auto {
		tx, e := a.db.BeginTx(ctx, nil)
		if e != nil {
			return e
		}
		defer tx.Rollback()
		if e = a.saveRightsSearchResultTx(tx, res, nil, localOnly); e != nil {
			return e
		}
		return tx.Commit()
	}
	a.scanMu.Lock()
	defer a.scanMu.Unlock()
	_, fresh, err := a.get(res.ID)
	if err == nil {
		var h string
		h, err = hashOpenFile(fresh)
		fresh.Close()
		if h != res.Hash {
			err = errors.New("Файл изменился")
		}
	}
	if err == nil && ctx.Err() == nil {
		latest := a.localRightsCandidates(t, map[string]*licenseCandidate{})
		current, ok := automaticRight(t, latest, res.External)
		if !ok || current.License != v.License || current.Evidence != v.Evidence {
			err = errors.New("Локальная лицензия изменилась")
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		res.State = "failed"
		res.Error = "Файл изменился или недоступен"
		return a.saveRightsSearchResult(res, nil)
	}
	return a.saveRightsSearchResult(res, &v)
}
func (a *App) runRightsSearchStages(ctx context.Context) error {
	_, _ = a.db.ExecContext(ctx, "DELETE FROM rights_archive_cache WHERE updated<?", time.Now().Add(-24*time.Hour).Unix())
	c, zc := searchArchiveClient(), newZXClient()
	// ZX-Art original downloads use the shared domain limit.
	zc.client.Transport = c.Transport
	zc.delay = 0
	return a.runRightsSearchWithPlan(ctx, a.newRightsLookupPlan(c, zc))
}
func (a *App) runRightsSearchWithPlan(ctx context.Context, plan *rightsLookupPlan) error {
	var localOnly bool
	if e := a.db.QueryRow("SELECT local_only FROM rights_search_options WHERE id=1").Scan(&localOnly); e != nil {
		return e
	}
	var remaining int
	if e := a.db.QueryRow("SELECT count(*) FROM rights_search_queue WHERE state='pending'").Scan(&remaining); e != nil {
		return e
	}
	a.startRightsStage("local", remaining)
	cache := map[string]*licenseCandidate{}
	// Complete the entire local phase before issuing any per-track network IO.
	const batchSize = 128
	for ctx.Err() == nil {
		ids, e := a.rightsStageIDs(ctx, "pending", batchSize)
		if e != nil {
			return e
		}
		if len(ids) == 0 {
			break
		}
		type item struct {
			work         rightsLocalWork
			online, skip bool
		}
		batch := make([]item, 0, len(ids))
		for _, id := range ids {
			if ctx.Err() != nil {
				return nil
			}
			known, e := a.rightsTrackKnown(ctx, id)
			if e != nil {
				return e
			}
			if known {
				batch = append(batch, item{work: rightsLocalWork{Result: rightsSearchResult{ID: id}}, skip: true})
				continue
			}
			if len(cache) > 12000 {
				cache = map[string]*licenseCandidate{}
			}
			w := a.prepareLocalRightsWork(ctx, id, plan, cache)
			if ctx.Err() != nil {
				return nil
			}
			_, auto := automaticRight(w.grantTrack(), w.Result.Local, w.Result.External)
			if auto && w.Result.State != "failed" && (localOnly || !hasITWorkDeclaration(w.grantTrack(), w.Result.Local) || !plan.hasOnline(w.Track.Format)) {
				if e = a.finishRightsWork(ctx, &w, localOnly); e != nil {
					return e
				}
				continue
			}
			online := !localOnly && plan.hasOnline(w.Track.Format) && w.Result.Hash != "" && formatInfo(w.Track.Format).Family != "audio"
			batch = append(batch, item{work: w, online: online})
		}
		if ctx.Err() != nil {
			return nil
		}
		tx, e := a.db.BeginTx(ctx, nil)
		if e != nil {
			return e
		}
		for _, v := range batch {
			switch {
			case v.skip:
				e = a.skipRightsTrack(tx, v.work.Result.ID)
			case v.online:
				e = a.saveStagedRightsWork(tx, v.work)
			default:
				e = a.saveRightsSearchResultTx(tx, &v.work.Result, nil, localOnly)
			}
			if e != nil {
				tx.Rollback()
				return e
			}
		}
		if e = plan.flushLocalStats(tx); e != nil {
			tx.Rollback()
			return e
		}
		if e = tx.Commit(); e != nil {
			return e
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	if e := a.db.QueryRow("SELECT count(*) FROM rights_search_queue WHERE state='online'").Scan(&remaining); e != nil {
		return e
	}
	// Preserve the original online denominator on resume.
	if _, e := a.db.Exec("UPDATE rights_search_options SET online_total=max(online_total,?) WHERE id=1", remaining); e != nil {
		return e
	}
	a.startRightsStage("online", remaining)
	for ctx.Err() == nil {
		ids, e := a.rightsStageIDs(ctx, "online", 1)
		if e != nil {
			return e
		}
		if len(ids) == 0 {
			return nil
		}
		id := ids[0]
		known, e := a.rightsTrackKnown(ctx, id)
		if e != nil {
			return e
		}
		if known {
			tx, e := a.db.BeginTx(ctx, nil)
			if e != nil {
				return e
			}
			if e = a.skipRightsTrack(tx, id); e != nil {
				tx.Rollback()
				return e
			}
			if e = tx.Commit(); e != nil {
				return e
			}
			continue
		}
		var raw string
		var w rightsLocalWork
		if e = a.db.QueryRowContext(ctx, "SELECT payload FROM rights_search_local WHERE track_id=?", id).Scan(&raw); e != nil {
			return e
		}
		if e = json.Unmarshal([]byte(raw), &w); e != nil {
			return e
		}
		// A rescan or metadata edit between stages must not use obsolete identity.
		t, f, err := a.get(id)
		stale := err != nil
		if err == nil {
			st, se := f.Stat()
			f.Close()
			ts := []Track{t}
			if a.applyMetadata(ts) == nil {
				t = ts[0]
			}
			stale = se != nil || st.ModTime().UnixNano() != w.Modified || st.Size() != w.Track.Size || rightsStageIdentity(t) != w.Identity
		}
		if stale {
			w = a.prepareLocalRightsWork(ctx, id, plan, map[string]*licenseCandidate{})
		}
		if ctx.Err() != nil {
			return nil
		}
		_, auto := automaticRight(w.grantTrack(), w.Result.Local, w.Result.External)
		if w.Result.Hash != "" && (!auto || hasITWorkDeclaration(w.grantTrack(), w.Result.Local)) && !localOnly {
			for !a.rightsLookupMu.TryLock() {
				select {
				case <-ctx.Done():
					return nil
				case <-time.After(100 * time.Millisecond):
				}
			}
			lookupCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
			w.Result.External = plan.lookupOnline(lookupCtx, rightsLookup{Track: w.Track, SHA: w.Result.Hash, MD5: w.MD5}, w.Result.External)
			if lookupCtx.Err() != nil && ctx.Err() == nil {
				w.Result.External = append(w.Result.External, archiveHint{Provider: "Внешний поиск", Status: "error", Text: "Истекло время проверки источников"})
			}
			cancel()
			a.rightsLookupMu.Unlock()
			classifyRightsResult(&w.Result)
		}
		if ctx.Err() != nil {
			return nil
		}
		if e = a.finishRightsWork(ctx, &w, localOnly); e != nil {
			return e
		}
		if len(plan.stats) > 0 {
			tx, e := a.db.BeginTx(ctx, nil)
			if e != nil {
				return e
			}
			if e = plan.flushLocalStats(tx); e != nil {
				tx.Rollback()
				return e
			}
			if e = tx.Commit(); e != nil {
				return e
			}
		}
	}
	return nil
}
