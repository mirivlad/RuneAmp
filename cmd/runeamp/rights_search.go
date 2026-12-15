package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

type rightsSearchStatus struct {
	Phase           string            `json:"phase"`
	LocalOnly       bool              `json:"localOnly"`
	LocalPending    int               `json:"localPending"`
	OnlinePending   int               `json:"onlinePending"`
	OnlineTotal     int               `json:"onlineTotal"`
	Rate            float64           `json:"rate,omitempty"`
	ETA             int64             `json:"eta,omitempty"`
	Catalog         *rightsCatalogJob `json:"catalog,omitempty"`
	CatalogWarnings []string          `json:"catalogWarnings,omitempty"`
	State           string            `json:"state"`
	Scope           string            `json:"scope"`
	Error           string            `json:"error,omitempty"`
	Total           int               `json:"total"`
	Pending         int               `json:"pending"`
	Applied         int               `json:"applied"`
	Review          int               `json:"review"`
	Missing         int               `json:"missing"`
	Deferred        int               `json:"deferred"`
	Failed          int               `json:"failed"`
	Skipped         int               `json:"skipped"`
}
type rightsSearchResult struct {
	Format    string             `json:"format"`
	LookupKey string             `json:"lookupKey,omitempty"`
	ID        string             `json:"id"`
	Name      string             `json:"name"`
	State     string             `json:"state"`
	Hash      string             `json:"hash"`
	Local     []licenseCandidate `json:"local"`
	External  []archiveHint      `json:"external"`
	Updated   int64              `json:"updated"`
	Error     string             `json:"error,omitempty"`
}

func (a *App) initRightsSearch() error {
	_, e := a.db.Exec(`
 CREATE TABLE IF NOT EXISTS rights_search_job(id INTEGER PRIMARY KEY CHECK(id=1), state TEXT NOT NULL, error TEXT NOT NULL DEFAULT '');
 INSERT OR IGNORE INTO rights_search_job(id,state) VALUES(1,'idle');
 CREATE TABLE IF NOT EXISTS rights_search_scope(id INTEGER PRIMARY KEY CHECK(id=1),scope TEXT NOT NULL);
 INSERT OR IGNORE INTO rights_search_scope(id,scope) VALUES(1,'all');
 CREATE TABLE IF NOT EXISTS rights_search_options(id INTEGER PRIMARY KEY CHECK(id=1),local_only INTEGER NOT NULL DEFAULT 0,online_total INTEGER NOT NULL DEFAULT 0);
 INSERT OR IGNORE INTO rights_search_options(id) VALUES(1);
 CREATE TABLE IF NOT EXISTS rights_search_local(track_id TEXT PRIMARY KEY, payload TEXT NOT NULL);


 CREATE TABLE IF NOT EXISTS rights_search_queue(track_id TEXT PRIMARY KEY, state TEXT NOT NULL DEFAULT 'pending');
 CREATE INDEX IF NOT EXISTS rights_search_queue_state ON rights_search_queue(state,track_id);
 CREATE TABLE IF NOT EXISTS rights_search_results(track_id TEXT PRIMARY KEY, state TEXT NOT NULL, hash TEXT NOT NULL, result TEXT NOT NULL, updated INTEGER NOT NULL, retry INTEGER NOT NULL, attempts INTEGER NOT NULL);
 CREATE TABLE IF NOT EXISTS rights_track_provenance(track_id TEXT PRIMARY KEY, hash TEXT NOT NULL, sources TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS rights_search_results_state ON rights_search_results(state,updated);
 CREATE INDEX IF NOT EXISTS rights_search_results_hash ON rights_search_results(hash,updated);
 CREATE INDEX IF NOT EXISTS zxart_rights_filename ON zxart_catalog(lower(json_extract(record,'$.type')),lower(json_extract(record,'$.originalFileName'))) WHERE hash='';
 CREATE INDEX IF NOT EXISTS zxart_rights_title ON zxart_catalog(lower(json_extract(record,'$.type')),lower(json_extract(record,'$.title'))) WHERE hash='';
 `)
	if e == nil {
		e = a.migrateDeferredRightsResults()
	}
	return e
}
func (a *App) searchState() (rightsSearchStatus, error) {
	var s rightsSearchStatus
	e := a.db.QueryRow("SELECT j.state,j.error,s.scope FROM rights_search_job j JOIN rights_search_scope s ON j.id=s.id WHERE j.id=1").Scan(&s.State, &s.Error, &s.Scope)
	if e != nil {
		return s, e
	}
	rows, e := a.db.Query("SELECT state,count(*) FROM rights_search_queue GROUP BY state")
	if e != nil {
		return s, e
	}
	defer rows.Close()
	for rows.Next() {
		var state string
		var n int
		if e = rows.Scan(&state, &n); e != nil {
			return s, e
		}
		s.Total += n
		switch state {
		case "pending":
			s.LocalPending = n
		case "online":
			s.OnlinePending = n
		case "applied":
			s.Applied = n
		case "review":
			s.Review = n
		case "missing":
			s.Missing = n
		case "deferred":
			s.Deferred = n
		case "failed":
			s.Failed = n
		case "skipped":
			s.Skipped = n
		}
	}
	if e = rows.Err(); e != nil {
		return s, e
	}
	rows.Close()
	s.Pending = s.LocalPending + s.OnlinePending
	if e = a.db.QueryRow("SELECT local_only,online_total FROM rights_search_options WHERE id=1").Scan(&s.LocalOnly, &s.OnlineTotal); e != nil {
		return s, e
	}
	s.Phase = "idle"
	if s.LocalPending > 0 {
		s.Phase = "local"
	} else if s.OnlinePending > 0 {
		s.Phase = "online"
	} else if s.State == "running" {
		s.Phase = "finishing"
	}
	if s.State == "running" {
		a.fillRightsSearchRate(&s)
	}
	{
		job := a.catalogJobState()
		if job.State == "downloading" || job.State == "indexing" {
			s.Catalog = &job
			if s.State == "running" {
				s.Phase = "catalogs"
				s.Rate = 0
				s.ETA = 0
			}
		}
	}
	// Preserve the last update failure in the job UI and source statistics.
	// A stale but usable index is not removed or disabled.
	warnings, e := a.db.Query(`SELECT r.provider,r.error,coalesce(c.count,0) FROM rights_catalog_refresh r LEFT JOIN rights_catalog_state c ON c.provider=r.provider LEFT JOIN rights_provider_switches p ON p.provider=r.provider WHERE r.error<>'' AND coalesce(p.enabled,coalesce(c.count,0)>0)<>0 ORDER BY r.provider`)
	if e != nil {
		return s, e
	}
	defer warnings.Close()
	for warnings.Next() {
		var id, msg string
		var count int
		if e = warnings.Scan(&id, &msg, &count); e != nil {
			return s, e
		}
		if rightProviderDisabled(id) {
			continue
		}
		fallback := "нет локального индекса"
		if count > 0 {
			fallback = "используется прежний каталог"
		}
		s.CatalogWarnings = append(s.CatalogWarnings, catalogProviderName(id)+": "+msg+"; "+fallback)
	}
	return s, warnings.Err()
}
func (a *App) searchSetState(state, msg string) error {
	_, e := a.db.Exec("UPDATE rights_search_job SET state=?,error=? WHERE id=1", state, msg)
	return e
}
func validRightsScope(s string) bool {
	return s == "all" || s == "retro" || s == "tracker" || s == "chiptune" || s == "audio"
}
func rightsScopeMatches(scope, format string) bool {
	family := formatInfo(format).Family
	return scope == "all" || scope == family || scope == "retro" && (family == "tracker" || family == "chiptune")
}
func (a *App) prepareRightsSearch() error { return a.prepareRightsSearchScope("all") }
func (a *App) prepareRightsSearchScope(scope string) error {
	return a.prepareRightsSearchOptions(scope, false)
}
func (a *App) prepareRightsSearchOptions(scope string, recheck bool) error {
	return a.prepareRightsSearchMode(scope, recheck, false)
}
func (a *App) prepareRightsSearchMode(scope string, recheck, localOnly bool) error {
	if !validRightsScope(scope) {
		return errors.New("Неизвестная область поиска")
	}

	// Snapshot physical IDs, not virtual subsongs. No file or network IO in the transaction.
	a.mu.RLock()
	ids := make([]string, 0, len(a.tracks))
	for id, t := range a.tracks {
		if rightsScopeMatches(scope, t.Format) {
			ids = append(ids, id)
		}
	}
	a.mu.RUnlock()
	tx, e := a.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.Exec("DELETE FROM rights_search_queue"); e != nil {
		return e
	}
	if _, e = tx.Exec("DELETE FROM rights_search_local"); e != nil {
		return e
	}
	if _, e = tx.Exec("UPDATE rights_search_options SET local_only=?,online_total=0 WHERE id=1", localOnly); e != nil {
		return e
	}

	stmt, e := tx.Prepare(`INSERT INTO rights_search_queue(track_id)
 SELECT ? WHERE NOT EXISTS(SELECT 1 FROM publication_rights WHERE track_id=? AND license<>'unknown')
 AND (? OR NOT EXISTS(SELECT 1 FROM rights_search_results WHERE track_id=? AND retry>?))`)
	if e != nil {
		return e
	}
	defer stmt.Close()
	now := time.Now().Unix()
	for _, id := range ids {
		if _, e = stmt.Exec(id, id, recheck, id, now); e != nil {
			return e
		}
	}
	if _, e = tx.Exec("UPDATE rights_search_scope SET scope=? WHERE id=1", scope); e != nil {
		return e
	}
	if _, e = tx.Exec("UPDATE rights_search_job SET state='running',error='' WHERE id=1"); e != nil {
		return e
	}
	return tx.Commit()
}
func (a *App) launchRightsSearchLocked() {
	ctx, cancel := context.WithCancel(context.Background())
	a.rightsSearchCancel = cancel
	go func() {
		e := a.runRightsSearch(ctx)
		a.rightsSearchMu.Lock()
		defer a.rightsSearchMu.Unlock()
		defer func() { a.rightsSearchCancel = nil; cancel() }()
		if ctx.Err() != nil {
			return
		} // pause/cancel state is already durable
		if e != nil {
			_ = a.searchSetState("failed", e.Error())
			return
		}
		_ = a.searchSetState("done", "")
	}()
}
func (a *App) resumeRightsSearch() {
	a.rightsSearchMu.Lock()
	defer a.rightsSearchMu.Unlock()
	s, e := a.searchState()
	if e == nil && s.State == "running" && a.rightsSearchCancel == nil {
		a.launchRightsSearchLocked()
	}
}
func (a *App) rightsSearchControl(w http.ResponseWriter, r *http.Request) {
	// Read-only progress remains available during explicit catalog imports.
	if r.Method == "GET" {
		s, e := a.searchState()
		if e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		respond(w, s)
		return
	}

	if !a.rightsSearchMu.TryLock() {
		fail(w, 409, "Выполняется импорт каталога или другая операция поиска")
		return
	}
	defer a.rightsSearchMu.Unlock()
	if r.Method == "POST" {
		var p struct {
			Action    string
			Scope     string
			Recheck   bool
			LocalOnly bool
		}
		if !readQuery(w, r, &p, 4096) {
			return
		}
		s, e := a.searchState()
		if e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		switch p.Action {
		case "start":
			if a.rightsSearchCancel != nil || s.State == "paused" || s.State == "running" {
				fail(w, 409, "Поиск уже запущен или приостановлен")
				return
			}
			if p.Scope == "" {
				p.Scope = "all"
			}
			if !validRightsScope(p.Scope) {
				fail(w, 400, "Неизвестная область поиска")
				return
			}
			if e = a.prepareRightsSearchMode(p.Scope, p.Recheck, p.LocalOnly); e == nil {
				a.launchRightsSearchLocked()
			}
		case "resume":
			if a.rightsSearchCancel != nil || (s.State != "paused" && s.State != "failed") {
				fail(w, 409, "Нельзя продолжить поиск")
				return
			}
			if e = a.searchSetState("running", ""); e == nil {
				a.launchRightsSearchLocked()
			}
		case "pause", "cancel":
			if s.State != "running" && s.State != "paused" && s.State != "failed" {
				fail(w, 409, "Нет активного поиска")
				return
			}
			state := "paused"
			if p.Action == "cancel" {
				state = "cancelled"
			}
			e = a.searchSetState(state, "")
			if e == nil && a.rightsSearchCancel != nil {
				a.rightsSearchCancel()
			}
		default:
			fail(w, 400, "Неизвестное действие")
			return
		}
		if e != nil {
			fail(w, 500, "Ошибка сохранения поиска")
			return
		}
	}
	s, e := a.searchState()
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	respond(w, s)
}
func (a *App) rightsSearchReview(w http.ResponseWriter, r *http.Request) {
	// Stable cursor by track ID; keep earlier review results across runs.
	after := r.URL.Query().Get("after")
	state := r.URL.Query().Get("state")
	if state == "" {
		state = "review"
	}
	if state != "review" && state != "applied" && state != "missing" && state != "failed" && state != "deferred" {
		fail(w, 400, "Неизвестный статус")
		return
	}
	rows, e := a.db.Query(`SELECT x.result FROM rights_search_results x LEFT JOIN publication_rights p ON p.track_id=x.track_id
 WHERE x.state=? AND (?<>'review' OR coalesce(p.license,'unknown')='unknown') AND x.track_id>? ORDER BY x.track_id LIMIT 51`, state, state, after)
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	defer rows.Close()
	out := []rightsSearchResult{}
	for rows.Next() {
		var raw string
		var v rightsSearchResult
		if e = rows.Scan(&raw); e != nil || json.Unmarshal([]byte(raw), &v) != nil {
			fail(w, 500, "Ошибка результатов")
			return
		}
		out = append(out, v)
	}
	if rows.Err() != nil {
		fail(w, 500, "Ошибка результатов")
		return
	}
	next := ""
	if len(out) > 50 {
		out = out[:50]
		next = out[49].ID
	}
	respond(w, map[string]any{"items": out, "next": next})
}

// Accept only an explicit per-file declaration, or a structured per-work
// catalog license bound to the exact original SHA-256. General notices,
// prose, MD5-only matches and conflicting evidence remain manual review.
func automaticRight(t Track, local []licenseCandidate, external []archiveHint) (publicationRight, bool) {
	v := publicationRight{Visibility: "private"}
	var licenses = map[string]bool{}
	for _, h := range local {
		if strings.Contains(h.Source, " [тег ") && !validITWorkGrant(t, h) && (!explicitArchiveLicense(h.Text, h.License) || h.License == "unknown" || h.License == "reserved") {
			return v, false
		}
		licenses[h.License] = true
	}
	for _, h := range external {
		if h.License != "" {
			licenses[h.License] = true
		}
		// Transport failures are not contradictory evidence. Keep them in
		// the search journal, but they cannot invalidate a positive grant.
		// An actual conflicting license above still vetoes the decision.
		if h.Status == "review" || h.Status == "archive-only" {
			return v, false
		}
	}
	if len(licenses) != 1 {
		return v, false
	}
	author := strings.TrimSpace(t.Author)
	title := t.Title
	if title == "" {
		title = t.Name
	}
	for _, h := range local {
		if validITWorkGrant(t, h) {
			v.License = h.License
			v.Evidence = h.Source + " — " + h.Text
			author = h.DeclaredAuthor
			break
		}
		if h.Source != t.Source+"/"+t.Path+".license" {
			continue
		}
		if strings.TrimSpace(h.Text) != "SPDX-License-Identifier: "+h.License {
			continue
		}
		v.License = h.License
		v.Evidence = h.Source + " — " + h.Text
		break
	}
	// All exact CC attribution evidence must agree, even if the first
	// exact source already provides a grant.
	exactAuthor := author
	for _, h := range external {
		if h.Exact && h.Status == "candidate" && strings.HasPrefix(h.License, "CC-BY-") {
			if h.Author == "" || exactAuthor != "" && rightsKey(exactAuthor) != rightsKey(h.Author) {
				return publicationRight{Visibility: "private"}, false
			}
			exactAuthor = h.Author
		}
	}
	for _, h := range external {
		if h.Exact && h.Status == "candidate" && h.License != "" && h.Source != "" {
			if strings.HasPrefix(h.License, "CC-BY-") && author != "" && rightsKey(author) != rightsKey(h.Author) {
				return publicationRight{Visibility: "private"}, false
			}

			v.License = h.License
			v.TrustedManifest = h.TrustedManifest
			v.Evidence = h.Source + " — " + h.Text
			author = strings.TrimSpace(h.Author)
			break
		}
	}
	if v.License == "" || v.License == "unknown" || v.License == "reserved" || !validLicense(v.License) {
		return v, false
	}
	if strings.HasPrefix(v.License, "CC-BY-") && author == "" {
		return v, false
	}
	if author != "" {
		v.Credit = author + " — " + title
		if strings.HasPrefix(v.Evidence, "https://") {
			v.Credit += " — " + strings.SplitN(v.Evidence, " — ", 2)[0]
		}
	}
	return v, true
}

// A new snapshot can resolve earlier misses still in retry cooldown.
// Add only previously absent unknown tracks in the chosen scope, retaining
// the current queue and never reprocessing known rights or completed rows.
func (a *App) requeueUnknownAfterCatalogRefresh(ctx context.Context) error {
	var scope string
	if e := a.db.QueryRowContext(ctx, "SELECT scope FROM rights_search_scope WHERE id=1").Scan(&scope); e != nil {
		return e
	}
	a.mu.RLock()
	ids := make([]string, 0, len(a.tracks))
	for id, t := range a.tracks {
		if rightsScopeMatches(scope, t.Format) {
			ids = append(ids, id)
		}
	}
	a.mu.RUnlock()
	tx, e := a.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	stmt, e := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO rights_search_queue(track_id) SELECT ? WHERE NOT EXISTS(SELECT 1 FROM publication_rights WHERE track_id=? AND license<>'unknown')`)
	if e != nil {
		return e
	}
	defer stmt.Close()
	for _, id := range ids {
		if _, e = stmt.ExecContext(ctx, id, id); e != nil {
			return e
		}
	}
	return tx.Commit()
}
func (a *App) runRightsSearch(ctx context.Context) error {
	// Refresh selected official catalogs once, before file processing.
	// Do not hold rightsSearchMu: pause/cancel and progress must remain live.
	for !a.rightsLookupMu.TryLock() {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(100 * time.Millisecond):
		}
	}
	changed, e := a.refreshSelectedCatalogs(ctx, a.refreshOfficialCatalog)
	a.rightsLookupMu.Unlock()
	if ctx.Err() != nil {
		return nil
	}
	if e != nil {
		return e
	}
	if changed {
		// A renewed catalog invalidates staged local evidence, not completed decisions.
		if e = a.resetStagedRightsSearch(ctx); e != nil {
			if ctx.Err() != nil {
				return nil
			}
			return e
		}
		if e = a.requeueUnknownAfterCatalogRefresh(ctx); e != nil {
			if ctx.Err() != nil {
				return nil
			}
			return e
		}
	}
	return a.runRightsSearchStages(ctx)
}

func hasReviewHint(hints []archiveHint) bool {
	for _, h := range hints {
		if h.Status == "candidate" || h.Status == "review" || h.Status == "archive-only" {
			return true
		}
	}
	return false
}
func hasFailedHint(hints []archiveHint) bool {
	for _, h := range hints {
		if h.Status == "error" || h.Status == "backoff" || h.Status == "query-error" {
			return true
		}
	}
	return false
}
func (a *App) saveRightsSearchResult(res *rightsSearchResult, v *publicationRight) error {
	tx, e := a.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = a.saveRightsSearchResultTx(tx, res, v, false); e != nil {
		return e
	}
	return tx.Commit()
}
func (a *App) saveRightsSearchResultTx(tx *sql.Tx, res *rightsSearchResult, v *publicationRight, localOnly bool) error {
	var e error
	if v != nil && v.TrustedManifest > 0 {
		active, err := trustedStillActive(tx, v.TrustedManifest, res.Hash, v.License)
		if err != nil {
			return err
		}
		if !active {
			v = nil
			res.State = "review"
			res.External = append(res.External, archiveHint{Provider: "Доверенный каталог", Status: "review", Text: "Разрешение отозвано до завершения проверки"})
		}
	}
	if v != nil {
		// Never overwrite an existing manual record, even explicit Unknown; never publish.
		n, e := tx.Exec(`INSERT INTO publication_rights(track_id,license,evidence,visibility,sha256,credit)
  VALUES(?,?,?,'private',?,?) ON CONFLICT(track_id) DO NOTHING`, res.ID, v.License, v.Evidence+" — "+time.Unix(res.Updated, 0).UTC().Format(time.RFC3339), res.Hash, v.Credit)
		if e != nil {
			return e
		}
		count, e := n.RowsAffected()
		if e != nil {
			return e
		}
		if count == 1 {
			if v.TrustedManifest > 0 {
				if _, e = tx.Exec("INSERT INTO rights_trusted_applied(track_id,manifest_id,sha) VALUES(?,?,?)", res.ID, v.TrustedManifest, res.Hash); e != nil {
					return e
				}
			}
			res.State = "applied"
		} else {
			res.State = "review"
		}
	}
	res.Updated = time.Now().Unix()
	var attempts int
	var oldHash, oldRaw string
	err := tx.QueryRow("SELECT attempts,hash,result FROM rights_search_results WHERE track_id=?", res.ID).Scan(&attempts, &oldHash, &oldRaw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if e = rememberTrackProvenance(tx, res, oldHash, oldRaw); e != nil {
		return e
	}
	attempts++
	delay := 7 * 24 * time.Hour
	if res.State == "failed" {
		delay = time.Hour * time.Duration(1<<min(attempts-1, 5))
	}
	if res.State == "review" {
		delay = 7 * 24 * time.Hour
	}
	if res.State == "deferred" {
		delay = 10 * time.Minute
	}
	if localOnly && res.State != "failed" {
		delay = 0
	}
	raw, e := json.Marshal(res)
	if e != nil {
		return e
	}
	_, e = tx.Exec(`INSERT INTO rights_search_results(track_id,state,hash,result,updated,retry,attempts) VALUES(?,?,?,?,?,?,?)
 ON CONFLICT(track_id) DO UPDATE SET state=excluded.state,hash=excluded.hash,result=excluded.result,updated=excluded.updated,retry=excluded.retry,attempts=excluded.attempts`, res.ID, res.State, res.Hash, string(raw), res.Updated, res.Updated+int64(delay/time.Second), attempts)
	if e != nil {
		return e
	}
	if _, e = tx.Exec("UPDATE rights_search_queue SET state=? WHERE track_id=?", res.State, res.ID); e != nil {
		return e
	}
	_, e = tx.Exec("DELETE FROM rights_search_local WHERE track_id=?", res.ID)
	return e
}

func (a *App) migrateDeferredRightsResults() error {
	tx, e := a.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.Exec(`UPDATE rights_search_results SET state='deferred',result=json_set(result,'$.state','deferred'),retry=0
 WHERE state='failed' AND json_valid(result) AND coalesce(json_extract(result,'$.error'),'')=''
 AND EXISTS(SELECT 1 FROM json_each(result,'$.external') WHERE json_extract(value,'$.status') IN ('backoff','error','query-error'))`); e != nil {
		return e
	}
	if _, e = tx.Exec(`UPDATE rights_search_queue SET state='deferred' WHERE state='failed' AND EXISTS(SELECT 1 FROM rights_search_results r WHERE r.track_id=rights_search_queue.track_id AND r.state='deferred')`); e != nil {
		return e
	}
	return tx.Commit()
}
