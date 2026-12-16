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

// A fresh configuration is private. Existing databases stay in legacy mode
// until the administrator explicitly selects the new access policy.
func (a *App) initMusicAccess() error {
	_, err := a.db.Exec(`CREATE TABLE IF NOT EXISTS music_access_config(id INTEGER PRIMARY KEY CHECK(id=1), enabled INTEGER NOT NULL DEFAULT 0, visibility TEXT NOT NULL DEFAULT 'private');
 INSERT OR IGNORE INTO music_access_config(id, enabled, visibility) VALUES(1,0,'private');`)
	return err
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

// Only visibility changes; legacy fields are retained for rollback.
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
		_, err = tx.Exec(`INSERT INTO publication_rights(track_id,license,evidence,visibility,sha256,credit) VALUES(?,'unknown','',?,'','') ON CONFLICT(track_id) DO UPDATE SET visibility=excluded.visibility`, id, p.Visibility)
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
