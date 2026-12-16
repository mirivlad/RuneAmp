package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
)

type publicationRight struct {
	TrustedManifest int64  `json:"-"`
	License         string `json:"license"`
	Evidence        string `json:"evidence"`
	Credit          string `json:"credit"`
	Visibility      string `json:"visibility"`
	Hash            string `json:"-"`
}
type publicationCatalog struct {
	simpleAccess  bool
	accessDefault string
	policy        string
	records       map[string]publicationRight
	blocked       map[int64]map[string]bool
	targets       map[string]bool
	audiences     map[string]audiencePolicy
	folders       map[string]folderRight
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
		err = a.initMusicAccess()
	}
	if err == nil {
		err = a.initAudienceRights()
	}
	if err == nil {
		err = a.initRightsProviders()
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
	tx, e := a.db.Begin()
	if e != nil {
		return c, e
	}
	defer tx.Rollback()
	if e = loadAudienceRights(tx, &c, nil); e != nil {
		return c, e
	}
	if c.simpleAccess {
		rows, err := tx.Query("SELECT track_id,visibility FROM publication_rights")
		if err != nil {
			return c, err
		}
		for rows.Next() {
			var id, vis string
			if err = rows.Scan(&id, &vis); err != nil {
				rows.Close()
				return c, err
			}
			c.records[id] = publicationRight{Visibility: vis}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return c, err
		}
		return c, tx.Commit()
	}
	rows, e := tx.Query(`SELECT p.policy,coalesce(r.track_id,''),coalesce(r.license,''),coalesce(r.evidence,''),coalesce(r.visibility,''),coalesce(r.sha256,''),coalesce(r.credit,'') FROM publication_policy p LEFT JOIN publication_rights r ON 1=1 WHERE p.id=1`)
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
		b, e := tx.Query("SELECT size,sha256 FROM rights_blocked_hashes")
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
		tr, e := tx.Query("SELECT DISTINCT t.track_id FROM rights_claim_targets t JOIN rights_claims c ON c.id=t.claim_id WHERE c.state='hide'")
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
		tr.Close()

	}
	return c, tx.Commit()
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
	return c.allowedTrack(Track{ID: id, Path: "."}, "guest")
}
func (a *App) rightsRole(r *http.Request) string {
	if a.accounts == nil {
		return "guest"
	}
	return a.accounts.who(r).Role
}
func (a *App) isRightsAdmin(r *http.Request) bool { return a.rightsRole(r) == "admin" }
func (a *App) trackAudienceFlags(c publicationCatalog, t Track, buf *[]byte) (bool, bool) {
	guest, listener := c.allowedTrack(t, "guest"), c.allowedTrack(t, "listener")
	if c.simpleAccess {
		return guest, listener
	}
	if (guest || listener) && len(c.blocked[t.Size]) > 0 {
		if *buf == nil {
			*buf = make([]byte, 128<<10)
		}
		h, e := a.hashDuplicate(context.Background(), t, *buf)
		if e != nil || c.blocked[t.Size][h] {
			return false, false
		}
	}
	return guest, listener
}
func (a *App) filterRights(ts []Track, private bool) ([]Track, error) {
	role := "guest"
	if private {
		role = "admin"
	}
	return a.filterRightsRole(ts, role)
}
func (a *App) filterRightsRole(ts []Track, role string) ([]Track, error) {
	if !a.rightsEnabled {
		return ts, nil
	}
	c, e := a.publicationCatalog()
	if e != nil {
		return nil, e
	}
	out := ts[:0]
	var buf []byte
	for _, t := range ts {
		v := c.right(t.ID)
		if !c.simpleAccess {
			t.License = v.License
			t.LicenseCredit = v.Credit
		} else {
			t.License = ""
			t.LicenseCredit = ""
		}
		t.PublicAllowed, t.ListenerAllowed = a.trackAudienceFlags(c, t, &buf)
		if role == "admin" || role == "listener" && t.ListenerAllowed || role == "guest" && t.PublicAllowed {
			out = append(out, t)
		}
	}
	return out, nil
}
func (a *App) filterRequestRights(w http.ResponseWriter, r *http.Request, ts []Track) ([]Track, bool) {
	ts, e := a.filterRightsRole(ts, a.rightsRole(r))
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
	role := a.rightsRole(r)
	if !a.rightsEnabled || role == "admin" {
		return true
	}
	id, _, ok := splitSongID(t.ID)
	if !ok {
		return false
	}
	c := publicationCatalog{records: map[string]publicationRight{}, blocked: map[int64]map[string]bool{}, targets: map[string]bool{}}
	tx, e := a.db.Begin()
	if e != nil {
		return false
	}
	defer tx.Rollback()
	if e = loadAudienceRights(tx, &c, &t); e != nil {
		return false
	}
	if c.simpleAccess {
		var vis string
		if e = tx.QueryRow("SELECT COALESCE((SELECT visibility FROM publication_rights WHERE track_id=?),'inherit')", id).Scan(&vis); e != nil {
			return false
		}
		c.records[id] = publicationRight{Visibility: vis}
		return c.allowedTrack(t, role) && tx.Commit() == nil
	}
	var v publicationRight
	e = tx.QueryRow(`SELECT p.policy,coalesce(r.license,'unknown'),coalesce(r.evidence,''),coalesce(r.visibility,'inherit'),coalesce(r.sha256,''),coalesce(r.credit,'') FROM publication_policy p LEFT JOIN publication_rights r ON r.track_id=? WHERE p.id=1`, id).Scan(&c.policy, &v.License, &v.Evidence, &v.Visibility, &v.Hash, &v.Credit)
	if e != nil {
		return false
	}
	c.records[id] = v
	if !c.allowedTrack(t, role) {
		return false
	}
	if c.simpleAccess {
		return tx.Commit() == nil
	}
	blocked := map[string]bool{}
	if a.claimsEnabled {
		var target int
		if e = tx.QueryRow("SELECT count(*) FROM rights_claim_targets t JOIN rights_claims c ON c.id=t.claim_id WHERE c.state='hide' AND t.track_id=?", id).Scan(&target); e != nil || target > 0 {
			return false
		}
		st, e := f.Stat()
		if e != nil {
			return false
		}
		rows, e := tx.Query("SELECT sha256 FROM rights_blocked_hashes WHERE size=?", st.Size())
		if e != nil {
			return false
		}
		for rows.Next() {
			var h string
			if rows.Scan(&h) != nil {
				rows.Close()
				return false
			}
			blocked[h] = true
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return false
		}
	}
	if e = tx.Commit(); e != nil {
		return false
	}
	unknown := v.License == "unknown"
	if unknown && len(blocked) == 0 {
		return true
	}
	h, e := hashOpenFile(f)
	if e != nil || blocked[h] {
		return false
	}
	return unknown || h == v.Hash
}
func (a *App) rightsPolicy(w http.ResponseWriter, r *http.Request) {
	if r.Method == "PUT" {
		var p struct {
			Policy          string
			Guest, Listener *audiencePolicy
		}
		if !readQuery(w, r, &p, 8192) {
			return
		}
		if p.Policy != "" {
			if !validPolicy(p.Policy) || p.Guest != nil || p.Listener != nil {
				fail(w, 400, "Неизвестная политика")
				return
			}
			v := presetAudience(p.Policy)
			p.Guest = &v
			p.Listener = &v
		} else if p.Guest == nil || p.Listener == nil || !validAudience(*p.Guest) || !validAudience(*p.Listener) {
			fail(w, 400, "Некорректная матрица")
			return
		}
		tx, e := a.db.Begin()
		if e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		defer tx.Rollback()
		// Keep the legacy policy column conservative for custom matrices.
		legacy := p.Policy
		if legacy == "" {
			legacy = "private"
		}
		if _, e = tx.Exec("UPDATE publication_policy SET policy=? WHERE id=1", legacy); e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		for role, v := range map[string]*audiencePolicy{"guest": p.Guest, "listener": p.Listener} {
			raw, e := json.Marshal(v)
			if e != nil {
				fail(w, 500, "Ошибка БД")
				return
			}
			if _, e = tx.Exec("UPDATE publication_audiences SET config=? WHERE role=?", string(raw), role); e != nil {
				fail(w, 500, "Ошибка БД")
				return
			}
		}
		if e = tx.Commit(); e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
	}
	c, e := a.publicationCatalog()
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	respond(w, map[string]any{"policy": c.policy, "guest": c.audience("guest"), "listener": c.audience("listener")})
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
	if (p.Visibility == "public" || p.Visibility == "registered") && strings.HasPrefix(p.License, "CC-BY-") && p.Credit == "" {
		fail(w, 400, "Укажите публичную атрибуцию автора")
		return
	}
	if len(p.IDs) == 0 || len(p.IDs) > 1000 || !validLicense(p.License) || len(p.Evidence) > 4096 || !validVisibility(p.Visibility) || (p.Visibility == "public" || p.Visibility == "registered") && (p.Evidence == "" || p.License == "unknown" || p.License == "reserved") {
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
		// Changing visibility alone retains the dependency. A new independent
		// manual license/evidence replaces the automatic trust decision.
		if _, e = tx.Exec(`DELETE FROM rights_trusted_applied WHERE track_id=? AND EXISTS(SELECT 1 FROM publication_rights WHERE track_id=? AND (license<>? OR evidence<>? OR sha256<>?))`, id, id, p.License, p.Evidence, h); e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}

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
