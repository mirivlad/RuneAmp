package main

import (
	"database/sql"
	"fmt"
	"net/http"
	"os"
	"path"
)

type trackAccessRule struct{ Visibility string }
type accessCatalog struct {
	accessDefault string
	records       map[string]trackAccessRule
	folders       map[string]folderAccessRule
}

func (c accessCatalog) right(id string) trackAccessRule {
	if base, _, ok := splitSongID(id); ok {
		id = base
	}
	if v, ok := c.records[id]; ok {
		return v
	}
	return trackAccessRule{Visibility: "inherit"}
}
func (c accessCatalog) allowedTrack(t Track, role string) bool {
	if role == "admin" {
		return true
	}
	if _, _, ok := splitSongID(t.ID); !ok {
		return false
	}
	folder, _ := c.folderAccess(t.Source, path.Dir(t.Path))
	return musicAccessAllowed(role, c.accessDefault, folder, c.right(t.ID).Visibility)
}
func loadMusicAccess(tx *sql.Tx, c *accessCatalog, track *Track) error {
	var enabled bool
	if err := tx.QueryRow("SELECT enabled,visibility FROM music_access_config WHERE id=1").Scan(&enabled, &c.accessDefault); err != nil {
		return err
	}
	if !enabled || !validVisibility(c.accessDefault) || c.accessDefault == "inherit" {
		return fmt.Errorf("invalid access configuration")
	}
	c.folders = map[string]folderAccessRule{}
	query := "SELECT source,path,visibility,recursive FROM publication_folders"
	args := []any{}
	if track != nil {
		parent := path.Dir(track.Path)
		query += " WHERE source=? AND path IN (?"
		args = append(args, track.Source, parent)
		for parent != "." && parent != "/" {
			parent = path.Dir(parent)
			query += ",?"
			args = append(args, parent)
		}
		query += ")"
	}
	rows, err := tx.Query(query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var f folderAccessRule
		if err = rows.Scan(&f.Source, &f.Path, &f.Visibility, &f.Recursive); err != nil {
			return err
		}
		if !validVisibility(f.Visibility) {
			return fmt.Errorf("invalid folder access")
		}
		c.folders[f.Source+"\x00"+f.Path] = f
	}
	return rows.Err()
}
func (a *App) accessCatalog() (accessCatalog, error) {
	c := accessCatalog{accessDefault: "private", records: map[string]trackAccessRule{}}
	if !a.accessEnabled {
		c.accessDefault = "public"
		return c, nil
	}
	tx, err := a.db.Begin()
	if err != nil {
		return c, err
	}
	defer tx.Rollback()
	if err = loadMusicAccess(tx, &c, nil); err != nil {
		return c, err
	}
	rows, err := tx.Query("SELECT track_id,visibility FROM music_access_tracks")
	if err != nil {
		return c, err
	}
	for rows.Next() {
		var id, vis string
		if err = rows.Scan(&id, &vis); err != nil {
			rows.Close()
			return c, err
		}
		c.records[id] = trackAccessRule{Visibility: vis}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return c, err
	}
	return c, tx.Commit()
}
func (a *App) accessRole(r *http.Request) string {
	if a.accounts == nil {
		return "guest"
	}
	return a.accounts.who(r).Role
}
func (a *App) isAccessAdmin(r *http.Request) bool { return a.accessRole(r) == "admin" }

func (a *App) trackAudienceFlags(c accessCatalog, t Track) (bool, bool) {
	if !a.accessEnabled {
		return true, true
	}
	folder, _ := c.folderAccess(t.Source, path.Dir(t.Path))
	if _, _, ok := splitSongID(t.ID); !ok {
		return false, false
	}
	listener := musicAccessAllowed("listener", c.accessDefault, folder, c.right(t.ID).Visibility)
	return listener && musicAccessAllowed("guest", c.accessDefault, folder, c.right(t.ID).Visibility), listener
}
func (a *App) filterAccess(ts []Track, private bool) ([]Track, error) {
	role := "guest"
	if private {
		role = "admin"
	}
	return a.filterAccessRole(ts, role)
}
func (a *App) filterAccessRole(ts []Track, role string) ([]Track, error) {
	if !a.accessEnabled {
		return ts, nil
	}
	c, err := a.accessCatalog()
	if err != nil {
		return nil, err
	}
	out := ts[:0]
	for _, t := range ts {
		t.PublicAllowed, t.ListenerAllowed = a.trackAudienceFlags(c, t)
		if role == "admin" || role == "listener" && t.ListenerAllowed || role == "guest" && t.PublicAllowed {
			out = append(out, t)
		}
	}
	return out, nil
}
func (a *App) filterRequestAccess(w http.ResponseWriter, r *http.Request, ts []Track) ([]Track, bool) {
	ts, err := a.filterAccessRole(ts, a.accessRole(r))
	if err != nil {
		fail(w, 500, "Ошибка доступа")
		return nil, false
	}
	return ts, true
}
func (a *App) mayServe(r *http.Request, t Track, _ *os.File) bool {
	role := a.accessRole(r)
	if !a.accessEnabled || role == "admin" {
		return true
	}
	id, _, ok := splitSongID(t.ID)
	if !ok {
		return false
	}
	c := accessCatalog{records: map[string]trackAccessRule{}}
	tx, err := a.db.Begin()
	if err != nil {
		return false
	}
	defer tx.Rollback()
	if err = loadMusicAccess(tx, &c, &t); err != nil {
		return false
	}
	var vis string
	if err = tx.QueryRow("SELECT COALESCE((SELECT visibility FROM music_access_tracks WHERE track_id=?),'inherit')", id).Scan(&vis); err != nil {
		return false
	}
	c.records[id] = trackAccessRule{Visibility: vis}
	return c.allowedTrack(t, role) && tx.Commit() == nil
}
