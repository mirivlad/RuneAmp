package main

import (
	"net/http"
	"strings"
	"time"
)

type rightsClaim struct {
	ID      int64  `json:"id"`
	TrackID string `json:"trackId"`
	Contact string `json:"contact"`
	Reason  string `json:"reason"`
	State   string `json:"state"`
	Created int64  `json:"created"`
}

func (a *App) initClaims() error {
	_, e := a.db.Exec(`CREATE TABLE IF NOT EXISTS rights_claims(id INTEGER PRIMARY KEY AUTOINCREMENT,track_id TEXT NOT NULL,contact TEXT NOT NULL,reason TEXT NOT NULL,state TEXT NOT NULL DEFAULT 'pending',created INTEGER NOT NULL);
 CREATE INDEX IF NOT EXISTS rights_claims_state ON rights_claims(state,created);`)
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
	res, e := a.db.Exec(`INSERT INTO rights_claims(track_id,contact,reason,created) SELECT ?,?,?,? WHERE (SELECT count(*) FROM rights_claims WHERE state='pending')<2000 AND (SELECT count(*) FROM rights_claims WHERE track_id=? AND state='pending')<20 AND NOT EXISTS(SELECT 1 FROM rights_claims WHERE track_id=? AND contact=? AND reason=? AND state='pending')`, base, p.Contact, p.Reason, time.Now().Unix(), base, base, p.Contact, p.Reason)
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	n, e := res.RowsAffected()
	if e != nil || n == 0 {
		fail(w, 429, "Лимит обращений или повторное обращение")
		return
	}
	respond(w, map[string]bool{"received": true})
}
func (a *App) rightsClaims(w http.ResponseWriter, r *http.Request) {
	rows, e := a.db.Query("SELECT id,track_id,contact,reason,state,created FROM rights_claims ORDER BY (state='pending') DESC,id DESC LIMIT 2000")
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	defer rows.Close()
	out := []rightsClaim{}
	for rows.Next() {
		var c rightsClaim
		if e = rows.Scan(&c.ID, &c.TrackID, &c.Contact, &c.Reason, &c.State, &c.Created); e != nil {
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
		ID     int64
		Action string
	}
	if !readQuery(w, r, &p, 4096) {
		return
	}
	if p.ID < 1 || (p.Action != "hide" && p.Action != "dismiss") {
		fail(w, 400, "Некорректное действие")
		return
	}
	tx, e := a.db.Begin()
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	defer tx.Rollback()
	var id string
	if e = tx.QueryRow("SELECT track_id FROM rights_claims WHERE id=? AND state='pending'", p.ID).Scan(&id); e != nil {
		fail(w, 404, "Обращение недоступно")
		return
	}
	if p.Action == "hide" {
		if _, e = tx.Exec("INSERT INTO publication_rights(track_id,license,evidence,visibility,sha256) VALUES(?,'unknown','','private','') ON CONFLICT(track_id) DO UPDATE SET visibility='private'", id); e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
	}
	if _, e = tx.Exec("UPDATE rights_claims SET state=? WHERE id=?", p.Action, p.ID); e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	if e = tx.Commit(); e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	respond(w, map[string]bool{"ok": true})
}
