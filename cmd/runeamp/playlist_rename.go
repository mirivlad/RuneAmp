package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
)

// Rename without replacing an existing playlist, preserving its contents and owner.
func renamePlaylist(db *sql.DB, accounts *Accounts, public bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		var p struct {
			OldName string `json:"oldName"`
			Name    string `json:"name"`
		}
		if json.NewDecoder(r.Body).Decode(&p) != nil || strings.TrimSpace(p.OldName) == "" || len(p.OldName) > 120 || strings.TrimSpace(p.Name) == "" || len(p.Name) > 120 {
			fail(w, 400, "Некорректное название")
			return
		}
		owner := accounts.who(r)
		if owner.Role == "guest" || (public && owner.Role != "admin") {
			fail(w, 403, "Нет доступа")
			return
		}
		// The target primary key is checked by SQLite in the same statement. OR IGNORE
		// prevents replacement even if another request creates the name concurrently.
		var res sql.Result
		var err error
		if public {
			res, err = db.Exec("UPDATE OR IGNORE playlists SET name=? WHERE name=?", p.Name, p.OldName)
		} else {
			res, err = db.Exec("UPDATE OR IGNORE personal_playlists SET name=? WHERE owner=? AND name=?", p.Name, owner.Name, p.OldName)
		}
		if err != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		n, err := res.RowsAffected()
		if err != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		if n == 0 {
			fail(w, 409, "Плейлист не найден или название уже занято")
			return
		}
		respond(w, map[string]string{"name": p.Name})
	}
}
