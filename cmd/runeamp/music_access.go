package main

import "net/http"

// musicAccessAllowed is the common decision rule for the simplified access
// model. Each level can only restrict its parent. Inherited rules add no
// restriction; private, registered and public are ordered audiences.
// This helper does not migrate or alter existing access on its own.
func musicAccessAllowed(role string, levels ...string) bool {
	if role == "admin" {
		return true
	}
	if len(levels) == 0 || levels[0] == "inherit" {
		return false
	}
	required := 2
	for _, level := range levels {
		var allowed int
		switch level {
		case "inherit":
			continue
		case "private":
			allowed = 0
		case "registered":
			allowed = 1
		case "public":
			allowed = 2
		default:
			return false
		}
		if allowed < required {
			required = allowed
		}
	}
	switch role {
	case "listener":
		return required >= 1
	case "guest":
		return required >= 2
	default:
		return false
	}
}

func (a *App) musicAccessPolicy(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPut {
		var p struct {
			Visibility string `json:"visibility"`
		}
		if !readQuery(w, r, &p, 8192) {
			return
		}
		if p.Visibility != "private" && p.Visibility != "registered" && p.Visibility != "public" {
			fail(w, 400, "Некорректный уровень доступа")
			return
		}
		if _, err := a.db.Exec("UPDATE music_access_config SET enabled=1,visibility=? WHERE id=1", p.Visibility); err != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
	}
	var visibility string
	var enabled bool
	if err := a.db.QueryRow("SELECT enabled,visibility FROM music_access_config WHERE id=1").Scan(&enabled, &visibility); err != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	respond(w, map[string]any{"enabled": enabled, "visibility": visibility})
}

// Only visibility changes; historical data is not modified.
func (a *App) musicAccessTracks(w http.ResponseWriter, r *http.Request) {
	var p struct {
		IDs        []string `json:"ids"`
		Visibility string   `json:"visibility"`
	}
	if !readQuery(w, r, &p, 1<<20) {
		return
	}
	if len(p.IDs) == 0 || len(p.IDs) > 1000 || !validVisibility(p.Visibility) {
		fail(w, 400, "Некорректные данные доступа")
		return
	}
	a.scanMu.Lock()
	defer a.scanMu.Unlock()
	records := map[string]bool{}
	for _, id := range p.IDs {
		base, _, ok := splitSongID(id)
		if !ok {
			fail(w, 400, "Некорректный трек")
			return
		}
		if records[base] {
			continue
		}
		_, f, err := a.get(base)
		if err != nil {
			fail(w, 404, "Трек недоступен")
			return
		}
		f.Close()
		records[base] = true
	}
	tx, err := a.db.Begin()
	if err != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	defer tx.Rollback()
	for id := range records {
		_, err = tx.Exec(`INSERT INTO music_access_tracks(track_id,visibility) VALUES(?,?) ON CONFLICT(track_id) DO UPDATE SET visibility=excluded.visibility`, id, p.Visibility)
		if err != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
	}
	if tx.Commit() != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	respond(w, map[string]int{"updated": len(records)})
}

// initSimpleAccess is the production startup path. An inactive old policy
// becomes private, not an implicit grant of access. Historical records remain.
func (a *App) initSimpleAccess() error {
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	initial := env("RUNEAMP_INITIAL_MUSIC_ACCESS", "private")
	if initial != "public" && initial != "registered" {
		initial = "private"
	}
	var legacy int
	if err = tx.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name IN ('publication_policy','publication_rights')").Scan(&legacy); err != nil {
		return err
	}
	if legacy > 0 {
		initial = "private"
	}
	if _, err = tx.Exec(`CREATE TABLE IF NOT EXISTS publication_folders(source TEXT NOT NULL,path TEXT NOT NULL,visibility TEXT NOT NULL,recursive INTEGER NOT NULL,PRIMARY KEY(source,path));
 CREATE TABLE IF NOT EXISTS music_access_config(id INTEGER PRIMARY KEY CHECK(id=1),enabled INTEGER NOT NULL DEFAULT 1,visibility TEXT NOT NULL DEFAULT 'private');
 CREATE TABLE IF NOT EXISTS music_access_tracks(track_id TEXT PRIMARY KEY,visibility TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS music_access_migrations(id INTEGER PRIMARY KEY);`); err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT OR IGNORE INTO music_access_config(id,enabled,visibility) VALUES(1,1,?)", initial); err != nil {
		return err
	}
	if _, err = tx.Exec("UPDATE music_access_config SET enabled=1,visibility='private' WHERE enabled=0"); err != nil {
		return err
	}
	var migrated, oldTracks int
	if err = tx.QueryRow("SELECT count(*) FROM music_access_migrations WHERE id=1").Scan(&migrated); err != nil {
		return err
	}
	if migrated == 0 {
		if err = tx.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name='publication_rights'").Scan(&oldTracks); err != nil {
			return err
		}
		if oldTracks > 0 {
			if _, err = tx.Exec("INSERT OR IGNORE INTO music_access_tracks(track_id,visibility) SELECT track_id,CASE WHEN visibility IN ('inherit','private','registered','public') THEN visibility ELSE 'private' END FROM publication_rights"); err != nil {
				return err
			}
		}
		if _, err = tx.Exec("INSERT INTO music_access_migrations VALUES(1)"); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	a.accessEnabled = true
	return nil
}

func (a *App) musicAccessDetails(w http.ResponseWriter, r *http.Request) {
	var ids []string
	if !readQuery(w, r, &ids, 1<<20) {
		return
	}
	if len(ids) == 0 || len(ids) > 1000 {
		fail(w, 400, "Некорректный список треков")
		return
	}
	c, err := a.accessCatalog()
	if err != nil {
		fail(w, 500, "Ошибка доступа")
		return
	}
	out := map[string]string{}
	for _, id := range ids {
		if _, _, ok := splitSongID(id); !ok {
			fail(w, 400, "Некорректный трек")
			return
		}
		out[id] = c.right(id).Visibility
	}
	respond(w, out)
}
