package main

import (
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// An administrator approves a specific immutable manifest, not a remote
// provider or future updates to an imported catalog. Every row identifies
// the whole physical work by SHA-256. Author aliases alone never grant rights.
type trustedGrant struct {
	SHA      string `json:"sha256"`
	Author   string `json:"author"`
	License  string `json:"license"`
	Source   string `json:"source"`
	Evidence string `json:"evidence"`
}
type trustedManifest struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	ApprovedBy string `json:"approvedBy"`
	RevokedBy  string `json:"revokedBy,omitempty"`
	Scope      string `json:"scope"`
	Created    int64  `json:"created"`
	Revoked    int64  `json:"revoked,omitempty"`
	Reason     string `json:"reason,omitempty"`
	Count      int    `json:"count"`
	Applied    int    `json:"applied"`
}

func (a *App) initTrustedRights() error {
	_, e := a.db.Exec(`
 CREATE TABLE IF NOT EXISTS rights_trusted_manifests(id INTEGER PRIMARY KEY AUTOINCREMENT,name TEXT NOT NULL,scope TEXT NOT NULL,created INTEGER NOT NULL,approved_by TEXT NOT NULL,revoked INTEGER NOT NULL DEFAULT 0,reason TEXT NOT NULL DEFAULT '',revoked_by TEXT NOT NULL DEFAULT '');
 CREATE TABLE IF NOT EXISTS rights_trusted_grants(manifest_id INTEGER NOT NULL,sha TEXT NOT NULL,author TEXT NOT NULL,license TEXT NOT NULL,source TEXT NOT NULL,evidence TEXT NOT NULL,PRIMARY KEY(manifest_id,sha));
 CREATE INDEX IF NOT EXISTS rights_trusted_sha ON rights_trusted_grants(sha);
 CREATE TABLE IF NOT EXISTS rights_trusted_applied(track_id TEXT PRIMARY KEY,manifest_id INTEGER NOT NULL,sha TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS rights_trusted_applied_manifest ON rights_trusted_applied(manifest_id);
 `)
	return e
}
func validTrustedGrant(g *trustedGrant) bool {
	g.SHA = strings.ToLower(strings.TrimSpace(g.SHA))
	g.Author = strings.TrimSpace(g.Author)
	g.License = strings.TrimSpace(g.License)
	g.Source = strings.TrimSpace(g.Source)
	g.Evidence = strings.TrimSpace(g.Evidence)
	b, e := hex.DecodeString(g.SHA)
	return e == nil && len(b) == 32 && len(g.Author) > 0 && len(g.Author) <= 256 && validLicense(g.License) && g.License != "unknown" && g.License != "reserved" && validRightsURL(g.Source) && len(g.Evidence) >= 10 && len(g.Evidence) <= 4096
}
func (a *App) trustedRightsLookup(in rightsLookup) []archiveHint {
	const name = "Доверенный каталог"
	if in.SHA == "" {
		return []archiveHint{{Provider: name, Status: "not-found"}}
	}
	rows, e := a.db.Query(`SELECT g.manifest_id,g.author,g.license,g.source,g.evidence,m.name,m.scope FROM rights_trusted_grants g JOIN rights_trusted_manifests m ON m.id=g.manifest_id WHERE g.sha=? AND m.revoked=0 ORDER BY m.id LIMIT 2`, in.SHA)
	if e != nil {
		return []archiveHint{{Provider: name, Status: "error"}}
	}
	defer rows.Close()
	out := []archiveHint{}
	for rows.Next() {
		var id int64
		var author, license, source, evidence, n, scope string
		if e = rows.Scan(&id, &author, &license, &source, &evidence, &n, &scope); e != nil {
			return []archiveHint{{Provider: name, Status: "error"}}
		}
		out = append(out, archiveHint{Provider: name, Source: source, Author: author, License: license, Status: "candidate", Exact: true, TrustedManifest: id, Text: fmt.Sprintf("Подтверждённый администратором каталог #%d (%s) · %s · %s", id, n, scope, evidence)})
	}
	if rows.Err() != nil {
		return []archiveHint{{Provider: name, Status: "error"}}
	}
	if len(out) > 1 {
		return []archiveHint{{Provider: name, Status: "review", Text: "Несколько действующих доверенных разрешений для SHA-256"}}
	}
	if len(out) == 0 {
		return []archiveHint{{Provider: name, Status: "not-found"}}
	}
	return out
}
func (a *App) trustedManifestList(w http.ResponseWriter, before int64) {
	rows, e := a.db.Query(`SELECT m.id,m.name,m.scope,m.created,m.revoked,m.reason,m.approved_by,m.revoked_by,(SELECT count(*) FROM rights_trusted_grants g WHERE g.manifest_id=m.id),(SELECT count(*) FROM rights_trusted_applied a WHERE a.manifest_id=m.id) FROM rights_trusted_manifests m WHERE (?=0 OR m.id<?) ORDER BY m.id DESC LIMIT 200`, before, before)
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	defer rows.Close()
	out := []trustedManifest{}
	for rows.Next() {
		var v trustedManifest
		if e = rows.Scan(&v.ID, &v.Name, &v.Scope, &v.Created, &v.Revoked, &v.Reason, &v.ApprovedBy, &v.RevokedBy, &v.Count, &v.Applied); e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		out = append(out, v)
	}
	if rows.Err() != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	respond(w, out)
}
func (a *App) trustedManifestAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	actor := a.accounts.who(r).Name
	switch r.Method {
	case "GET":
		if raw := r.URL.Query().Get("id"); raw != "" {
			id, e := strconv.ParseInt(raw, 10, 64)
			if e != nil || id <= 0 {
				fail(w, 400, "Некорректный каталог")
				return
			}
			var exists int
			if e = a.db.QueryRow("SELECT count(*) FROM rights_trusted_manifests WHERE id=?", id).Scan(&exists); e != nil {
				fail(w, 500, "Ошибка БД")
				return
			}
			if exists == 0 {
				fail(w, 404, "Каталог не найден")
				return
			}
			rows, e := a.db.Query("SELECT sha,author,license,source,evidence FROM rights_trusted_grants WHERE manifest_id=? ORDER BY sha", id)
			if e != nil {
				fail(w, 500, "Ошибка БД")
				return
			}
			defer rows.Close()
			entries := []trustedGrant{}
			for rows.Next() {
				var g trustedGrant
				if e = rows.Scan(&g.SHA, &g.Author, &g.License, &g.Source, &g.Evidence); e != nil {
					fail(w, 500, "Ошибка БД")
					return
				}
				entries = append(entries, g)
			}
			if rows.Err() != nil {
				fail(w, 500, "Ошибка БД")
				return
			}
			respond(w, entries)
			return
		}
		before := int64(0)
		if raw := r.URL.Query().Get("before"); raw != "" {
			var e error
			before, e = strconv.ParseInt(raw, 10, 64)
			if e != nil || before <= 0 {
				fail(w, 400, "Некорректная страница")
				return
			}
		}
		a.trustedManifestList(w, before)
		return
	case "POST":
		var p struct {
			Name, Scope string
			Confirmed   bool
			Entries     []trustedGrant
		}
		if !readQuery(w, r, &p, 8<<20) {
			return
		}
		p.Name = strings.TrimSpace(p.Name)
		p.Scope = strings.TrimSpace(p.Scope)
		if !p.Confirmed || len(p.Name) < 2 || len(p.Name) > 256 || len(p.Scope) < 10 || len(p.Scope) > 2048 || len(p.Entries) == 0 || len(p.Entries) > 1000 {
			fail(w, 400, "Укажите название, область разрешения, 1–1000 записей и подтвердите доверие")
			return
		}
		seen := map[string]bool{}
		for i := range p.Entries {
			g := &p.Entries[i]
			if !validTrustedGrant(g) || seen[g.SHA] {
				fail(w, 400, fmt.Sprintf("Некорректная или повторная запись %d", i+1))
				return
			}
			seen[g.SHA] = true
		}
		if !a.rightsSearchMu.TryLock() {
			fail(w, 409, "Завершите или отмените поиск")
			return
		}
		defer a.rightsSearchMu.Unlock()
		var state string
		if e := a.db.QueryRow("SELECT state FROM rights_search_job WHERE id=1").Scan(&state); e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		if a.rightsSearchCancel != nil || state == "running" || state == "paused" {
			fail(w, 409, "Завершите или отмените поиск")
			return
		}
		tx, e := a.db.Begin()
		if e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		defer tx.Rollback()
		var total int
		if e = tx.QueryRow("SELECT count(*) FROM rights_trusted_grants").Scan(&total); e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		if total+len(p.Entries) > 100000 {
			fail(w, 409, "Лимит реестра")
			return
		}
		result, e := tx.Exec("INSERT INTO rights_trusted_manifests(name,scope,created,approved_by) VALUES(?,?,?,?)", p.Name, p.Scope, time.Now().Unix(), actor)
		if e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		id, e := result.LastInsertId()
		if e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		for _, g := range p.Entries {
			var n int
			if e = tx.QueryRow(`SELECT count(*) FROM rights_trusted_grants g JOIN rights_trusted_manifests m ON m.id=g.manifest_id WHERE g.sha=? AND m.revoked=0`, g.SHA).Scan(&n); e != nil {
				fail(w, 500, "Ошибка БД")
				return
			}
			if n != 0 {
				fail(w, 409, "Для SHA-256 уже есть действующее доверенное разрешение: "+g.SHA)
				return
			}
			if _, e = tx.Exec("INSERT INTO rights_trusted_grants VALUES(?,?,?,?,?,?)", id, g.SHA, g.Author, g.License, g.Source, g.Evidence); e != nil {
				fail(w, 500, "Ошибка БД")
				return
			}
		}
		if e = tx.Commit(); e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
	case "DELETE":
		var p struct {
			ID        int64
			Reason    string
			Confirmed bool
		}
		if !readQuery(w, r, &p, 8192) {
			return
		}
		p.Reason = strings.TrimSpace(p.Reason)
		if p.ID <= 0 || !p.Confirmed || len(p.Reason) < 10 || len(p.Reason) > 4096 {
			fail(w, 400, "Подтвердите отзыв и укажите основание")
			return
		}
		tx, e := a.db.Begin()
		if e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		defer tx.Rollback()
		n, e := tx.Exec("UPDATE rights_trusted_manifests SET revoked=?,reason=?,revoked_by=? WHERE id=? AND revoked=0", time.Now().Unix(), p.Reason, actor, p.ID)
		if e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		count, e := n.RowsAffected()
		if e != nil || count != 1 {
			fail(w, 404, "Действующий каталог не найден")
			return
		}
		// Immediately withdraw dependent automatic decisions, not independent
		// manual rights. Explicit private/unknown prevents accidental republication.
		if _, e = tx.Exec(`UPDATE publication_rights SET license='unknown',visibility='private',evidence=?,credit='' WHERE track_id IN (SELECT track_id FROM rights_trusted_applied WHERE manifest_id=?)`, "Отозван доверенный каталог: "+p.Reason, p.ID); e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		if _, e = tx.Exec(`UPDATE rights_search_results SET state='review',retry=0,result=json_insert(json_set(result,'$.state','review'),'$.external[#]',json_object('provider','Доверенный каталог','status','review','text','Доверенное разрешение отозвано')) WHERE track_id IN (SELECT track_id FROM rights_trusted_applied WHERE manifest_id=?)`, p.ID); e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		if _, e = tx.Exec(`UPDATE rights_search_queue SET state='review' WHERE state='applied' AND track_id IN (SELECT track_id FROM rights_trusted_applied WHERE manifest_id=?)`, p.ID); e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		if _, e = tx.Exec("DELETE FROM rights_trusted_applied WHERE manifest_id=?", p.ID); e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		if e = tx.Commit(); e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
	default:
		fail(w, 405, "Метод не поддерживается")
		return
	}
	a.trustedManifestList(w, 0)
}

// Check trust again inside the same transaction that writes rights. A
// result staged before a concurrent revocation cannot grant a license.
func trustedStillActive(tx *sql.Tx, id int64, sha, license string) (bool, error) {
	var n int
	e := tx.QueryRow(`SELECT count(*) FROM rights_trusted_grants g JOIN rights_trusted_manifests m ON m.id=g.manifest_id WHERE g.manifest_id=? AND g.sha=? AND g.license=? AND m.revoked=0`, id, sha, license).Scan(&n)
	if errors.Is(e, sql.ErrNoRows) {
		return false, nil
	}
	return n == 1, e
}
