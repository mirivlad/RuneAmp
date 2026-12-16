package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"path"
	"strings"
)

type audiencePolicy struct {
	Licenses []string `json:"licenses"`
	Explicit bool     `json:"explicit"`
}

var audienceLicenseGroups = []string{"public-domain", "CC0-1.0", "CC-BY", "CC-BY-SA", "CC-BY-NC", "CC-BY-NC-SA", "permission", "unknown"}

func licenseGroup(license string) string {
	for _, g := range []string{"CC-BY-NC-SA", "CC-BY-NC", "CC-BY-SA", "CC-BY"} {
		if strings.HasPrefix(license, g+"-") && validLicense(license) {
			return g
		}
	}
	return license
}
func validAudience(p audiencePolicy) bool {
	seen := map[string]bool{}
	for _, g := range p.Licenses {
		ok := false
		for _, v := range audienceLicenseGroups {
			if g == v {
				ok = true
				break
			}
		}
		if !ok || seen[g] {
			return false
		}
		seen[g] = true
	}
	return !(p.Explicit && seen["unknown"])
}
func presetAudience(policy string) audiencePolicy {
	p := audiencePolicy{Licenses: []string{}}
	if policy == "private" {
		return p
	}
	p.Licenses = []string{"public-domain", "CC0-1.0", "CC-BY", "CC-BY-SA", "permission"}
	if policy == "noncommercial" {
		p.Licenses = append(p.Licenses, "CC-BY-NC", "CC-BY-NC-SA")
	}
	if policy == "unverified" {
		p.Licenses = append(p.Licenses, "unknown")
	}
	p.Explicit = policy == "manual"
	return p
}
func (p audiencePolicy) permits(group string) bool {
	for _, g := range p.Licenses {
		if g == group {
			return true
		}
	}
	return false
}

type folderRight struct {
	Source     string `json:"source"`
	Path       string `json:"path"`
	Visibility string `json:"visibility"`
	Recursive  bool   `json:"recursive"`
}

func validVisibility(v string) bool {
	return v == "inherit" || v == "private" || v == "registered" || v == "public"
}
func (a *App) initAudienceRights() error {
	tx, e := a.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	_, e = tx.Exec(`CREATE TABLE IF NOT EXISTS publication_audiences(role TEXT PRIMARY KEY CHECK(role IN ('guest','listener')),config TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS publication_folders(source TEXT NOT NULL,path TEXT NOT NULL,visibility TEXT NOT NULL,recursive INTEGER NOT NULL,PRIMARY KEY(source,path));`)
	if e != nil {
		return e
	}
	var old string
	if e = tx.QueryRow("SELECT policy FROM publication_policy WHERE id=1").Scan(&old); e != nil {
		return e
	}
	raw, e := json.Marshal(presetAudience(old))
	if e != nil {
		return e
	}
	for _, role := range []string{"guest", "listener"} {
		if _, e = tx.Exec("INSERT OR IGNORE INTO publication_audiences(role,config) VALUES(?,?)", role, string(raw)); e != nil {
			return e
		}
	}
	return tx.Commit()
}

type rightsQuerier interface {
	Query(string, ...any) (*sql.Rows, error)
	QueryRow(string, ...any) *sql.Row
}

func loadAudienceRights(q rightsQuerier, c *publicationCatalog, track *Track) error {
	if err := q.QueryRow("SELECT enabled,visibility FROM music_access_config WHERE id=1").Scan(&c.simpleAccess, &c.accessDefault); err != nil {
		return err
	}
	if !c.simpleAccess {
		c.audiences = map[string]audiencePolicy{}
		rows, e := q.Query("SELECT role,config FROM publication_audiences")
		if e != nil {
			return e
		}
		for rows.Next() {
			var role, raw string
			var p audiencePolicy
			if e = rows.Scan(&role, &raw); e != nil {
				rows.Close()
				return e
			}
			if e = json.Unmarshal([]byte(raw), &p); e != nil || !validAudience(p) {
				rows.Close()
				return &invalidRightsConfig{}
			}
			c.audiences[role] = p
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return e
		}
		if len(c.audiences) != 2 {
			return &invalidRightsConfig{}
		}
	}
	c.folders = map[string]folderRight{}
	query := "SELECT source,path,visibility,recursive FROM publication_folders"
	args := []any{}
	if track != nil {
		parent := path.Dir(track.Path)
		query += " WHERE source=? AND path IN (?"
		args = append(args, track.Source, parent)
		for parent != "." {
			parent = path.Dir(parent)
			query += ",?"
			args = append(args, parent)
		}
		query += ")"
	}
	rows, e := q.Query(query, args...)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var f folderRight
		if e = rows.Scan(&f.Source, &f.Path, &f.Visibility, &f.Recursive); e != nil {
			return e
		}
		if !validVisibility(f.Visibility) {
			return &invalidRightsConfig{}
		}
		c.folders[f.Source+"\x00"+f.Path] = f
	}
	return rows.Err()
}

type invalidRightsConfig struct{}

func (*invalidRightsConfig) Error() string { return "invalid publication configuration" }

func (c publicationCatalog) audience(role string) audiencePolicy {
	if role != "listener" {
		role = "guest"
	}
	if c.audiences != nil {
		return c.audiences[role]
	}
	return presetAudience(c.policy)
}

// Restrictions compose monotonically: an ancestor's recursive restriction
// cannot be weakened by a descendant or a track. A public rule is explicit
// permission to apply the policy, never a license grant.
func (c publicationCatalog) folderAccess(source, dir string) (visibility string, explicit bool) {
	visibility = "inherit"
	for p := dir; ; p = path.Dir(p) {
		if f, ok := c.folders[source+"\x00"+p]; ok && (p == dir || f.Recursive) {
			switch f.Visibility {
			case "private":
				return "private", false
			case "registered":
				visibility = "registered"
				explicit = true
			case "public":
				if visibility == "inherit" {
					visibility = "public"
				}
				explicit = true
			}
		}
		if p == "." || p == "/" {
			break
		}
	}
	return
}
func (c publicationCatalog) allowedTrack(t Track, role string) bool {
	if role == "admin" || c.policy == "legacy" {
		return true
	}
	base, _, ok := splitSongID(t.ID)
	if c.simpleAccess {
		if !ok {
			return false
		}
		folder, _ := c.folderAccess(t.Source, path.Dir(t.Path))
		return musicAccessAllowed(role, c.accessDefault, folder, c.right(t.ID).Visibility)
	}
	if !ok || c.targets[base] {
		return false
	}
	r := c.right(t.ID)
	folder, explicit := c.folderAccess(t.Source, path.Dir(t.Path))
	if folder == "private" || r.Visibility == "private" || role != "listener" && (folder == "registered" || r.Visibility == "registered") {
		return false
	}
	p := c.audience(role)
	group := licenseGroup(r.License)
	if !p.permits(group) || r.License == "reserved" || !validLicense(r.License) {
		return false
	}
	if r.License == "unknown" {
		return !p.Explicit
	}
	if r.Evidence == "" || r.Hash == "" {
		return false
	}
	if strings.HasPrefix(r.License, "CC-BY-") && strings.TrimSpace(r.Credit) == "" {
		return false
	}
	individual := r.Visibility == "public" || r.Visibility == "registered"
	if r.License == "permission" {
		return individual
	}
	return !p.Explicit || individual || explicit
}

type folderRightsView struct {
	Rule      folderRight `json:"rule"`
	Effective string      `json:"effective"`
	Total     int         `json:"total"`
	Guests    int         `json:"guests"`
	Listeners int         `json:"listeners"`
}

func (a *App) folderRights(w http.ResponseWriter, r *http.Request) {
	f := folderRight{Source: r.URL.Query().Get("source"), Path: r.URL.Query().Get("path"), Visibility: "inherit", Recursive: true}
	if r.Method == "PUT" {
		if !readQuery(w, r, &f, 8192) {
			return
		}
	}
	root, ok := a.roots[f.Source]
	if !ok || !safeDirectory(root, f.Path) || !validVisibility(f.Visibility) {
		fail(w, 400, "Некорректная папка или публичность")
		return
	}
	if r.Method == "PUT" {
		a.scanMu.Lock()
		if !safeDirectory(root, f.Path) {
			a.scanMu.Unlock()
			fail(w, 409, "Папка изменилась")
			return
		}
		var e error
		if f.Visibility == "inherit" {
			_, e = a.db.Exec("DELETE FROM publication_folders WHERE source=? AND path=?", f.Source, f.Path)
		} else {
			_, e = a.db.Exec("INSERT INTO publication_folders(source,path,visibility,recursive) VALUES(?,?,?,?) ON CONFLICT(source,path) DO UPDATE SET visibility=excluded.visibility,recursive=excluded.recursive", f.Source, f.Path, f.Visibility, f.Recursive)
		}
		a.scanMu.Unlock()
		if e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
	}
	c, e := a.publicationCatalog()
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	if v, ok := c.folders[f.Source+"\x00"+f.Path]; ok {
		f = v
	} else {
		f.Visibility = "inherit"
		f.Recursive = true
	}
	effective, _ := c.folderAccess(f.Source, f.Path)
	result := folderRightsView{Rule: f, Effective: effective}
	// Effective access estimate from the indexed catalog; actual media requests
	// additionally validate the current file hash.
	ts := a.trackSnapshot()
	var buf []byte
	for _, t := range ts {
		if t.Source != f.Source || !(f.Path == "." || strings.HasPrefix(t.Path, f.Path+"/")) {
			continue
		}
		result.Total++
		guest, listener := a.trackAudienceFlags(c, t, &buf)
		if guest {
			result.Guests++
		}
		if listener {
			result.Listeners++
		}
	}
	respond(w, result)
}
