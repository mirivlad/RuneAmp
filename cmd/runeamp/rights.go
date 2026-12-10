package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"strings"
)

type publicationRight struct {
	License    string `json:"license"`
	Evidence   string `json:"evidence"`
	Credit     string `json:"credit"`
	Visibility string `json:"visibility"`
	Hash       string `json:"-"`
}
type publicationCatalog struct {
	policy  string
	records map[string]publicationRight
	blocked map[int64]map[string]bool
	targets map[string]bool
}

func validLicense(s string) bool {
	switch s {
	case "unknown", "reserved", "public-domain", "CC0-1.0", "permission":
		return true
	}
	for _, prefix := range []string{"CC-BY-", "CC-BY-SA-", "CC-BY-NC-", "CC-BY-NC-SA-"} {
		for _, version := range []string{"1.0", "2.0", "2.5", "3.0", "4.0"} {
			if s == prefix+version {
				return true
			}
		}
	}
	return false
}
func validPolicy(s string) bool {
	return s == "private" || s == "licensed" || s == "noncommercial" || s == "manual" || s == "unverified"
}
func (a *App) initRights() error {
	initial := env("RUNEAMP_INITIAL_PUBLICATION_POLICY", "private")
	if !validPolicy(initial) {
		initial = "private"
	}
	_, err := a.db.Exec(`CREATE TABLE IF NOT EXISTS publication_policy(id INTEGER PRIMARY KEY CHECK(id=1), policy TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS publication_rights(track_id TEXT PRIMARY KEY,license TEXT NOT NULL,evidence TEXT NOT NULL,visibility TEXT NOT NULL,sha256 TEXT NOT NULL,credit TEXT NOT NULL DEFAULT '');
 CREATE TABLE IF NOT EXISTS rights_archive_cache(hash TEXT PRIMARY KEY,result TEXT NOT NULL,updated INTEGER NOT NULL);`)
	if err == nil {
		_, err = a.db.Exec("INSERT OR IGNORE INTO publication_policy VALUES(1,?)", initial)
	}
	if err == nil {
		a.rightsEnabled = true
	}
	return err
}
func (a *App) publicationCatalog() (publicationCatalog, error) {
	c := publicationCatalog{policy: "private", records: map[string]publicationRight{}}
	if !a.rightsEnabled {
		c.policy = "legacy"
		return c, nil
	}
	// A single query gives a consistent policy/records snapshot, even during edits.
	rows, e := a.db.Query(`SELECT p.policy,coalesce(r.track_id,''),coalesce(r.license,''),coalesce(r.evidence,''),coalesce(r.visibility,''),coalesce(r.sha256,''),coalesce(r.credit,'') FROM publication_policy p LEFT JOIN publication_rights r ON 1=1 WHERE p.id=1`)
	if e != nil {
		return c, e
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var v publicationRight
		if e = rows.Scan(&c.policy, &id, &v.License, &v.Evidence, &v.Visibility, &v.Hash, &v.Credit); e != nil {
			return c, e
		}
		if id != "" {
			c.records[id] = v
		}
	}
	if e = rows.Err(); e != nil {
		return c, e
	}
	rows.Close()
	c.blocked = map[int64]map[string]bool{}
	if a.claimsEnabled {
		b, e := a.db.Query("SELECT size,sha256 FROM rights_blocked_hashes")
		if e != nil {
			return c, e
		}
		defer b.Close()
		for b.Next() {
			var size int64
			var h string
			if e = b.Scan(&size, &h); e != nil {
				return c, e
			}
			if c.blocked[size] == nil {
				c.blocked[size] = map[string]bool{}
			}
			c.blocked[size][h] = true
		}
		if e = b.Err(); e != nil {
			return c, e
		}
		b.Close()
		c.targets = map[string]bool{}
		tr, e := a.db.Query("SELECT DISTINCT t.track_id FROM rights_claim_targets t JOIN rights_claims c ON c.id=t.claim_id WHERE c.state='hide'")
		if e != nil {
			return c, e
		}
		defer tr.Close()
		for tr.Next() {
			var id string
			if e = tr.Scan(&id); e != nil {
				return c, e
			}
			c.targets[id] = true
		}
		if e = tr.Err(); e != nil {
			return c, e
		}

	}
	return c, nil
}
func (c publicationCatalog) right(id string) publicationRight {
	base, _, ok := splitSongID(id)
	if ok {
		id = base
	}
	if v, ok := c.records[id]; ok {
		return v
	}
	return publicationRight{License: "unknown", Visibility: "inherit"}
}
func (c publicationCatalog) allowed(id string) bool {
	if c.policy == "legacy" {
		return true
	}
	base, _, ok := splitSongID(id)
	if ok && c.targets[base] {
		return false
	}
	r := c.right(id)
	if c.policy == "private" || r.Visibility == "private" {
		return false
	}
	if c.policy == "unverified" && r.License == "unknown" {
		return true
	}
	if r.Evidence == "" || r.Hash == "" {
		return false
	}
	if strings.HasPrefix(r.License, "CC-BY-") && strings.TrimSpace(r.Credit) == "" {
		return false
	}
	if c.policy == "manual" && r.Visibility != "public" {
		return false
	}
	if r.License == "public-domain" || r.License == "CC0-1.0" {
		return validPolicy(c.policy)
	}
	if strings.HasPrefix(r.License, "CC-BY-") && validLicense(r.License) {
		if strings.HasPrefix(r.License, "CC-BY-NC-") {
			return c.policy == "noncommercial"
		}
		return validPolicy(c.policy)
	}
	if r.License == "permission" {
		return r.Visibility == "public" && validPolicy(c.policy)
	}
	return false
}
func (a *App) isRightsAdmin(r *http.Request) bool {
	return a.accounts != nil && a.accounts.who(r).Role == "admin"
}
func (a *App) filterRights(ts []Track, private bool) ([]Track, error) {
	c, e := a.publicationCatalog()
	if e != nil {
		return nil, e
	}
	if !a.rightsEnabled {
		return ts, nil
	}
	out := ts[:0]
	var buf []byte
	for _, t := range ts {
		v := c.right(t.ID)
		t.License = v.License
		t.LicenseCredit = v.Credit
		t.PublicAllowed = c.allowed(t.ID)
		if t.PublicAllowed && len(c.blocked[t.Size]) > 0 {
			if buf == nil {
				buf = make([]byte, 128<<10)
			}
			h, e := a.hashDuplicate(context.Background(), t, buf)
			t.PublicAllowed = e == nil && !c.blocked[t.Size][h]
		}
		if private || t.PublicAllowed {
			out = append(out, t)
		}
	}
	return out, nil
}
func (a *App) filterRequestRights(w http.ResponseWriter, r *http.Request, ts []Track) ([]Track, bool) {
	ts, e := a.filterRights(ts, a.isRightsAdmin(r))
	if e != nil {
		fail(w, 500, "Ошибка политики публикации")
		return nil, false
	}
	return ts, true
}
func hashOpenFile(f *os.File) (string, error) {
	h := sha256.New()
	if _, e := io.Copy(h, f); e != nil {
		return "", e
	}
	if _, e := f.Seek(0, io.SeekStart); e != nil {
		return "", e
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func (a *App) mayServe(r *http.Request, t Track, f *os.File) bool {
	if !a.rightsEnabled || a.isRightsAdmin(r) {
		return true
	}
	id, _, ok := splitSongID(t.ID)
	if !ok {
		return false
	}
	c := publicationCatalog{records: map[string]publicationRight{}}
	var v publicationRight
	e := a.db.QueryRow(`SELECT p.policy,coalesce(r.license,'unknown'),coalesce(r.evidence,''),coalesce(r.visibility,'inherit'),coalesce(r.sha256,''),coalesce(r.credit,'') FROM publication_policy p LEFT JOIN publication_rights r ON r.track_id=? WHERE p.id=1`, id).Scan(&c.policy, &v.License, &v.Evidence, &v.Visibility, &v.Hash, &v.Credit)
	if e != nil {
		return false
	}
	c.records[id] = v
	if !c.allowed(id) {
		return false
	}
	var count int
	if a.claimsEnabled {
		var target int
		if e := a.db.QueryRow("SELECT count(*) FROM rights_claim_targets t JOIN rights_claims c ON c.id=t.claim_id WHERE c.state='hide' AND t.track_id=?", id).Scan(&target); e != nil || target > 0 {
			return false
		}
		st, e := f.Stat()
		if e != nil {
			return false
		}
		if e = a.db.QueryRow("SELECT count(*) FROM rights_blocked_hashes WHERE size=?", st.Size()).Scan(&count); e != nil {
			return false
		}
	}
	unknown := c.policy == "unverified" && v.License == "unknown"
	if unknown && count == 0 {
		return true
	}
	h, e := hashOpenFile(f)
	if e != nil {
		return false
	}
	if count > 0 {
		var blocked int
		if e = a.db.QueryRow("SELECT count(*) FROM rights_blocked_hashes WHERE sha256=?", h).Scan(&blocked); e != nil || blocked > 0 {
			return false
		}
	}
	return unknown || h == v.Hash
}
func (a *App) rightsPolicy(w http.ResponseWriter, r *http.Request) {
	if r.Method == "PUT" {
		var p struct{ Policy string }
		if !readQuery(w, r, &p, 4096) {
			return
		}
		if !validPolicy(p.Policy) {
			fail(w, 400, "Неизвестная политика")
			return
		}
		if _, e := a.db.Exec("UPDATE publication_policy SET policy=? WHERE id=1", p.Policy); e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
	}
	c, e := a.publicationCatalog()
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	respond(w, map[string]string{"policy": c.policy})
}
func (a *App) rightsEdit(w http.ResponseWriter, r *http.Request) {
	var p struct {
		IDs                                   []string
		License, Evidence, Visibility, Credit string
	}
	if !readQuery(w, r, &p, 1<<20) {
		return
	}
	p.Evidence = strings.TrimSpace(p.Evidence)
	p.Credit = strings.TrimSpace(p.Credit)
	if len(p.Credit) > 4096 {
		fail(w, 400, "Слишком длинная атрибуция")
		return
	}
	if p.Visibility == "public" && strings.HasPrefix(p.License, "CC-BY-") && p.Credit == "" {
		fail(w, 400, "Укажите публичную атрибуцию автора")
		return
	}
	if len(p.IDs) == 0 || len(p.IDs) > 1000 || !validLicense(p.License) || len(p.Evidence) > 4096 || (p.Visibility != "inherit" && p.Visibility != "private" && p.Visibility != "public") || p.Visibility == "public" && (p.Evidence == "" || p.License == "unknown" || p.License == "reserved") {
		fail(w, 400, "Некорректные данные о правах")
		return
	}
	a.scanMu.Lock()
	defer a.scanMu.Unlock()
	records := map[string]string{}
	for _, id := range p.IDs {
		base, _, ok := splitSongID(id)
		if !ok {
			fail(w, 400, "Некорректный трек")
			return
		}
		if _, ok = records[base]; ok {
			continue
		}
		_, f, e := a.get(base)
		if e != nil {
			fail(w, 404, "Трек недоступен")
			return
		}
		h, e := hashOpenFile(f)
		f.Close()
		if e != nil {
			fail(w, 500, "Ошибка чтения файла")
			return
		}
		records[base] = h
	}
	tx, e := a.db.Begin()
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	defer tx.Rollback()
	for id, h := range records {
		if a.claimsEnabled && p.Visibility != "private" {
			var n int
			if e = tx.QueryRow("SELECT (SELECT count(*) FROM rights_claim_targets t JOIN rights_claims c ON c.id=t.claim_id WHERE c.state='hide' AND t.track_id=?)+(SELECT count(*) FROM rights_blocked_hashes WHERE sha256=?)", id, h).Scan(&n); e != nil {
				fail(w, 500, "Ошибка БД")
				return
			}
			if n > 0 {
				fail(w, 409, "Действует ограничение по жалобе; сначала рассмотрите снятие ограничения")
				return
			}
		}
		if _, e = tx.Exec("INSERT INTO publication_rights(track_id,license,evidence,visibility,sha256,credit) VALUES(?,?,?,?,?,?) ON CONFLICT(track_id) DO UPDATE SET license=excluded.license,evidence=excluded.evidence,visibility=excluded.visibility,sha256=excluded.sha256,credit=excluded.credit", id, p.License, p.Evidence, p.Visibility, h, p.Credit); e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
	}
	if e = tx.Commit(); e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	respond(w, map[string]int{"updated": len(records)})
}

// Administrative inspection keeps evidence private (it may contain correspondence).
func (a *App) rightsDetails(w http.ResponseWriter, r *http.Request) {
	var ids []string
	if !readQuery(w, r, &ids, 1<<20) {
		return
	}
	if len(ids) > 1000 {
		fail(w, 400, "Слишком много треков")
		return
	}
	c, e := a.publicationCatalog()
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	out := map[string]publicationRight{}
	for _, id := range ids {
		if validTrackID(id) {
			out[id] = c.right(id)
		}
	}
	respond(w, out)
}
