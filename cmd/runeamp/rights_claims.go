package main

import (
	"context"
	"net/http"
	"strings"
	"time"
)

type rightsClaim struct {
	ID       int64  `json:"id"`
	TrackID  string `json:"trackId"`
	Contact  string `json:"contact"`
	Reason   string `json:"reason"`
	State    string `json:"state"`
	Created  int64  `json:"created"`
	Decision string `json:"decision"`
	Hidden   int    `json:"hidden"`
}

func (a *App) initClaims() error {
	_, e := a.db.Exec(`CREATE TABLE IF NOT EXISTS rights_claims(id INTEGER PRIMARY KEY AUTOINCREMENT,track_id TEXT NOT NULL,contact TEXT NOT NULL,reason TEXT NOT NULL,state TEXT NOT NULL DEFAULT 'pending',created INTEGER NOT NULL,decision TEXT NOT NULL DEFAULT '');
 CREATE TABLE IF NOT EXISTS rights_claim_targets(claim_id INTEGER NOT NULL,track_id TEXT NOT NULL,PRIMARY KEY(claim_id,track_id));
 CREATE TABLE IF NOT EXISTS rights_blocked_hashes(claim_id INTEGER PRIMARY KEY,sha256 TEXT NOT NULL,size INTEGER NOT NULL);
 CREATE INDEX IF NOT EXISTS rights_blocked_size ON rights_blocked_hashes(size);
 CREATE INDEX IF NOT EXISTS rights_blocked_sha ON rights_blocked_hashes(sha256);
 CREATE INDEX IF NOT EXISTS rights_claim_target_track ON rights_claim_targets(track_id);
 CREATE TABLE IF NOT EXISTS rights_mail(claim_id INTEGER PRIMARY KEY,attempts INTEGER NOT NULL DEFAULT 0,next_attempt INTEGER NOT NULL DEFAULT 0,sent INTEGER NOT NULL DEFAULT 0);
 CREATE INDEX IF NOT EXISTS rights_claims_state ON rights_claims(state,created);`)
	if e != nil {
		return e
	}
	rows, e := a.db.Query("PRAGMA table_info(rights_claims)")
	if e != nil {
		return e
	}
	found := false
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var d any
		if e = rows.Scan(&cid, &name, &typ, &notnull, &d, &pk); e != nil {
			rows.Close()
			return e
		}
		if name == "decision" {
			found = true
		}
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	if !found {
		_, e = a.db.Exec("ALTER TABLE rights_claims ADD COLUMN decision TEXT NOT NULL DEFAULT ''")
		if e != nil {
			return e
		}
	}
	_, e = a.db.Exec("INSERT OR IGNORE INTO rights_mail(claim_id) SELECT id FROM rights_claims WHERE state='pending'; INSERT OR IGNORE INTO rights_claim_targets(claim_id,track_id) SELECT id,track_id FROM rights_claims WHERE state='hide'")
	if e == nil {
		a.claimsEnabled = true
	}
	return e
}
func (a *App) submitClaim(w http.ResponseWriter, r *http.Request) {
	var p struct{ TrackID, Contact, Reason string }
	if !readQuery(w, r, &p, 16384) {
		return
	}
	p.Contact = strings.TrimSpace(p.Contact)
	p.Reason = strings.TrimSpace(p.Reason)
	base, _, ok := splitSongID(p.TrackID)
	if !ok || len(p.Contact) < 3 || len(p.Contact) > 320 || len(p.Reason) < 10 || len(p.Reason) > 4000 {
		fail(w, 400, "Укажите трек, контакты и основания обращения")
		return
	}
	a.mu.RLock()
	_, ok = a.tracks[base]
	a.mu.RUnlock()
	if !ok {
		fail(w, 404, "Трек недоступен")
		return
	}
	// No anonymous caller can disable a track. Cap the pending queue and identical claims.
	tx, e := a.db.Begin()
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	defer tx.Rollback()
	res, e := tx.Exec(`INSERT INTO rights_claims(track_id,contact,reason,created) SELECT ?,?,?,? WHERE (SELECT count(*) FROM rights_claims WHERE state='pending')<2000 AND (SELECT count(*) FROM rights_claims WHERE track_id=? AND state='pending')<20 AND (SELECT count(*) FROM rights_claims WHERE contact=? AND created>?)<30 AND NOT EXISTS(SELECT 1 FROM rights_claims WHERE track_id=? AND contact=? AND reason=? AND state='pending')`, base, p.Contact, p.Reason, time.Now().Unix(), base, p.Contact, time.Now().Add(-24*time.Hour).Unix(), base, p.Contact, p.Reason)
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	n, e := res.RowsAffected()
	if e != nil || n == 0 {
		fail(w, 429, "Лимит обращений или повторное обращение")
		return
	}
	id, e := res.LastInsertId()
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	if _, e = tx.Exec("INSERT INTO rights_mail(claim_id) VALUES(?)", id); e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	if e = tx.Commit(); e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	a.wakeRightsMail()
	respond(w, map[string]any{"received": true, "id": id})
}
func (a *App) rightsClaims(w http.ResponseWriter, r *http.Request) {
	rows, e := a.db.Query("SELECT id,track_id,contact,reason,state,created,decision,(SELECT count(*) FROM rights_claim_targets WHERE claim_id=rights_claims.id) FROM rights_claims ORDER BY (state='pending') DESC,id DESC LIMIT 2000")
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	defer rows.Close()
	out := []rightsClaim{}
	for rows.Next() {
		var c rightsClaim
		if e = rows.Scan(&c.ID, &c.TrackID, &c.Contact, &c.Reason, &c.State, &c.Created, &c.Decision, &c.Hidden); e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		out = append(out, c)
	}
	if rows.Err() != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	respond(w, out)
}
func (a *App) resolveClaim(w http.ResponseWriter, r *http.Request) {
	var p struct {
		ID       int64
		Action   string
		Note     string
		Selected []string
	}
	if !readQuery(w, r, &p, 128<<10) {
		return
	}
	if p.ID < 1 || (p.Action != "hide" && p.Action != "dismiss") {
		fail(w, 400, "Некорректное действие")
		return
	}
	if len(p.Note) > 4000 || len(p.Selected) > 1000 {
		fail(w, 400, "Некорректное решение")
		return
	}
	var id string
	if e := a.db.QueryRow("SELECT track_id FROM rights_claims WHERE id=? AND state='pending'", p.ID).Scan(&id); e != nil {
		fail(w, 404, "Обращение недоступно")
		return
	}
	var copies claimCopies
	if p.Action == "hide" {
		if !a.rightsCopyMu.TryLock() {
			fail(w, 429, "Поиск копий уже выполняется")
			return
		}
		defer a.rightsCopyMu.Unlock()
		a.scanMu.Lock()
		defer a.scanMu.Unlock()
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer cancel()
		var e error
		copies, e = a.findClaimCopies(ctx, id)
		if e != nil {
			fail(w, 409, "Не удалось проверить копии; пересканируйте библиотеку")
			return
		}
	}
	tx, e := a.db.Begin()
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	defer tx.Rollback()
	res, e := tx.Exec("UPDATE rights_claims SET state=?,decision=? WHERE id=? AND state='pending'", p.Action, p.Note, p.ID)
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	n, e := res.RowsAffected()
	if e != nil || n != 1 {
		fail(w, 409, "Обращение уже рассмотрено")
		return
	}
	hidden := 0
	if p.Action == "hide" {
		hidden, e = a.hideClaimCopies(tx, p.ID, id, copies, p.Selected)
		if e != nil {
			fail(w, 409, "Не удалось применить ограничение; обновите список копий")
			return
		}
	}
	if e = tx.Commit(); e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	respond(w, map[string]any{"ok": true, "hidden": hidden, "skipped": copies.Skipped})
}
