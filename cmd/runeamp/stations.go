package main

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strings"
	"unicode"
)

type Station struct {
	License     string   `json:"license,omitempty"`
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Public      bool     `json:"public"`
	Query       string   `json:"query"`
	Folder      string   `json:"folder"`
	Formats     []string `json:"formats"`
	Author      string   `json:"author"`
	Platform    string   `json:"platform"`
	Chip        string   `json:"chip"`
	Group       string   `json:"group"`
	Year        string   `json:"year"`
	Profile     string   `json:"profile"`
	Family      string   `json:"family,omitempty"`
	Art         string   `json:"art,omitempty"`
	Color       string   `json:"color,omitempty"`
	ThemeSlot   string   `json:"themeSlot,omitempty"`
	HomeHidden  bool     `json:"homeHidden,omitempty"`
	ShowEmpty   bool     `json:"showEmpty,omitempty"`
	Order       int      `json:"order"`
}

func (a *App) initStations() error {
	_, e := a.db.Exec("CREATE TABLE IF NOT EXISTS stations(id TEXT PRIMARY KEY, config TEXT NOT NULL, public INTEGER NOT NULL)")
	return e
}
func stationValid(s *Station) bool {
	s.License = ""
	s.ShowEmpty = false
	for _, p := range []*string{&s.Name, &s.Description, &s.Query, &s.Folder, &s.Author, &s.Platform, &s.Chip, &s.Group, &s.Year, &s.Art, &s.Color, &s.Family, &s.ThemeSlot} {
		*p = strings.TrimSpace(*p)
		if len(*p) > 512 || strings.IndexFunc(*p, unicode.IsControl) >= 0 {
			return false
		}
	}
	if len([]rune(s.Art)) > 12 || s.Order < 0 || s.Order > 1000000 {
		return false
	}
	switch s.ThemeSlot {
	case "", "zx", "ts", "tracker", "audio":
	default:
		return false
	}
	switch s.Color {
	case "", "blue", "green", "purple", "orange", "rose", "teal", "gold":
	default:
		return false
	}
	if !knownFamily(s.Family) {
		return false
	}
	if s.Name == "" || len(s.Name) > 120 || len(s.Formats) > 64 {
		return false
	}
	if s.Folder != "" {
		for _, p := range strings.Split(s.Folder, "/") {
			if p == "" || p == "." || p == ".." {
				return false
			}
		}
	}
	switch s.Profile {
	case "random", "balanced", "discovery", "favorites":
	default:
		return false
	}
	seen := map[string]bool{}
	for _, f := range s.Formats {
		if _, ok := formats[f]; !ok || seen[f] {
			return false
		}
		seen[f] = true
	}
	if s.Formats == nil {
		s.Formats = []string{}
	}
	return true
}
func (a *App) stationList(admin bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := "SELECT config FROM stations"
		if !admin {
			q += " WHERE public=1"
		}
		q += " ORDER BY id"
		rows, e := a.db.QueryContext(r.Context(), q)
		if e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		defer rows.Close()
		out := []Station{}
		for rows.Next() {
			var raw string
			var s Station
			if rows.Scan(&raw) != nil || json.Unmarshal([]byte(raw), &s) != nil {
				fail(w, 500, "Ошибка БД")
				return
			}
			out = append(out, s)
		}
		if rows.Err() != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		rows.Close()
		if !admin {
			tracks, err := a.filterRightsRole(a.trackSnapshot(), a.rightsRole(r))
			if err != nil {
				fail(w, 500, "Ошибка доступа")
				return
			}
			if err = a.applyMetadata(tracks); err != nil {
				fail(w, 500, "Ошибка метаданных")
				return
			}
			visible := out[:0]
			for _, station := range out {
				for _, track := range tracks {
					if stationMatches(track, station) {
						visible = append(visible, station)
						break
					}
				}
			}
			out = visible
		}
		for i := range out {
			out[i].License = ""
			out[i].ShowEmpty = false
		}
		sort.SliceStable(out, func(i, j int) bool { return out[i].Order < out[j].Order })
		respond(w, out)
	}
}
func (a *App) stationSave(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	var s Station
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(&s) != nil || d.Decode(new(any)) != io.EOF || !stationValid(&s) {
		fail(w, 400, "Некорректные параметры станции")
		return
	}
	tx, e := a.db.BeginTx(r.Context(), nil)
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	defer tx.Rollback()
	if s.ID == "" {
		var count int
		if e = tx.QueryRow("SELECT COUNT(*) FROM stations").Scan(&count); e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		if count >= 500 {
			fail(w, 400, "Достигнут лимит 500 станций")
			return
		}
		var id [16]byte
		if _, e = rand.Read(id[:]); e != nil {
			fail(w, 500, "Ошибка создания ID")
			return
		}
		s.ID = hex.EncodeToString(id[:])
		// Append after existing stations, including records from older releases.
		var maxOrder int
		if e = tx.QueryRow("SELECT COALESCE(MAX(CAST(json_extract(config,'$.order') AS INTEGER)),0) FROM stations").Scan(&maxOrder); e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		s.Order = maxOrder + 1
		raw, _ := json.Marshal(s)
		_, e = tx.Exec("INSERT INTO stations(id,config,public) VALUES(?,?,?)", s.ID, string(raw), s.Public)
	} else {
		var previous string
		e = tx.QueryRow("SELECT config FROM stations WHERE id=?", s.ID).Scan(&previous)
		if errors.Is(e, sql.ErrNoRows) {
			fail(w, 404, "Станция не найдена")
			return
		}
		if e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		var old Station
		if json.Unmarshal([]byte(previous), &old) != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		s.Order = old.Order
		raw, _ := json.Marshal(s)
		_, e = tx.Exec("UPDATE stations SET config=?,public=? WHERE id=?", string(raw), s.Public, s.ID)
	}
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	if e = tx.Commit(); e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	respond(w, s)
}
func (a *App) stationDelete(w http.ResponseWriter, r *http.Request) {
	result, e := a.db.ExecContext(r.Context(), "DELETE FROM stations WHERE id=?", r.PathValue("id"))
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	n, e := result.RowsAffected()
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	if n == 0 {
		fail(w, 404, "Станция не найдена")
		return
	}
	respond(w, map[string]bool{"ok": true})
}

// Reorder atomically. Reject stale or incomplete lists to avoid overwriting a
// concurrent administrator's changes.
func (a *App) stationOrder(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 32768)
	var ids []string
	d := json.NewDecoder(r.Body)
	if d.Decode(&ids) != nil || d.Decode(new(any)) != io.EOF || len(ids) > 500 {
		fail(w, 400, "Некорректный порядок")
		return
	}
	tx, e := a.db.BeginTx(r.Context(), nil)
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	defer tx.Rollback()
	var count int
	if e = tx.QueryRow("SELECT COUNT(*) FROM stations").Scan(&count); e != nil || count != len(ids) {
		fail(w, 409, "Список станций изменился")
		return
	}
	seen := map[string]bool{}
	for i, id := range ids {
		if seen[id] || len(id) != 32 {
			fail(w, 400, "Некорректный порядок")
			return
		}
		seen[id] = true
		result, e := tx.Exec("UPDATE stations SET config=json_set(config,'$.order',?) WHERE id=?", i+1, id)
		if e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		n, e := result.RowsAffected()
		if e != nil || n != 1 {
			fail(w, 409, "Список станций изменился")
			return
		}
	}
	if e = tx.Commit(); e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	respond(w, map[string]bool{"ok": true})
}
