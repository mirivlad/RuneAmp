package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const shareLimit = 100
const shareGlobalLimit = 2000
const sharePNGMax = 1 << 20
const sharedSkinStorageMax = 64 << 20

var shareTokenPattern = regexp.MustCompile("^[A-Za-z0-9_-]{24}$")
var shareSkinPattern = regexp.MustCompile("^(silver|classic|blue|violet|carbon|default|receiver|shared|server:[a-f0-9]{32,64})$")

type shareRecord struct {
	Token   string `json:"token"`
	URL     string `json:"url,omitempty"`
	Owner   string `json:"owner,omitempty"`
	Kind    string `json:"kind"`
	Scope   string `json:"scope,omitempty"`
	Target  string `json:"target"`
	Skin    string `json:"skin"`
	Created int64  `json:"created"`
	Expires int64  `json:"expires"`
	Preview []byte `json:"-"`
}
type shareView struct {
	Title       string  `json:"title"`
	Description string  `json:"description"`
	Kind        string  `json:"kind"`
	Skin        string  `json:"skin"`
	Tracks      []Track `json:"tracks"`
}

func (a *App) initShares() error {
	_, e := a.db.Exec(`CREATE TABLE IF NOT EXISTS shares(token TEXT PRIMARY KEY,owner TEXT NOT NULL,kind TEXT NOT NULL,scope TEXT NOT NULL,target TEXT NOT NULL,skin TEXT NOT NULL,created INTEGER NOT NULL,expires INTEGER NOT NULL,preview BLOB);
 CREATE INDEX IF NOT EXISTS shares_owner ON shares(owner,created);
 CREATE TABLE IF NOT EXISTS share_skin_archives(id TEXT PRIMARY KEY,archive BLOB NOT NULL);
 CREATE TRIGGER IF NOT EXISTS share_skin_gc AFTER DELETE ON shares WHEN OLD.skin LIKE 'shared:%' BEGIN
 DELETE FROM share_skin_archives WHERE id=substr(OLD.skin,8) AND NOT EXISTS(SELECT 1 FROM shares WHERE skin=OLD.skin);
 END;
 CREATE TRIGGER IF NOT EXISTS share_public_rename AFTER UPDATE OF name ON playlists BEGIN UPDATE shares SET target=NEW.name WHERE kind='playlist' AND scope='public' AND target=OLD.name; END;
 CREATE TRIGGER IF NOT EXISTS share_personal_rename AFTER UPDATE OF name ON personal_playlists BEGIN UPDATE shares SET target=NEW.name WHERE kind='playlist' AND scope='personal' AND owner=OLD.owner AND target=OLD.name; END;
 CREATE TRIGGER IF NOT EXISTS share_public_delete AFTER DELETE ON playlists BEGIN DELETE FROM shares WHERE kind='playlist' AND scope='public' AND target=OLD.name; END;
 CREATE TRIGGER IF NOT EXISTS share_personal_delete AFTER DELETE ON personal_playlists BEGIN DELETE FROM shares WHERE kind='playlist' AND scope='personal' AND owner=OLD.owner AND target=OLD.name; END;`)
	return e
}
func (a *App) readShare(token string) (shareRecord, error) {
	var s shareRecord
	if !shareTokenPattern.MatchString(token) {
		return s, sql.ErrNoRows
	}
	e := a.db.QueryRow("SELECT token,owner,kind,scope,target,skin,created,expires,preview FROM shares WHERE token=? AND (expires=0 OR expires>?)", token, time.Now().Unix()).Scan(&s.Token, &s.Owner, &s.Kind, &s.Scope, &s.Target, &s.Skin, &s.Created, &s.Expires, &s.Preview)
	return s, e
}
func (a *App) resolveShare(s shareRecord) (shareView, error) {
	v := shareView{Kind: s.Kind, Skin: s.Skin, Tracks: []Track{}}
	ids := []string{s.Target}
	if s.Kind == "playlist" {
		var raw string
		var e error
		if s.Scope == "personal" {
			e = a.db.QueryRow("SELECT ids FROM personal_playlists WHERE owner=? AND name=?", s.Owner, s.Target).Scan(&raw)
		} else {
			e = a.db.QueryRow("SELECT ids FROM playlists WHERE name=?", s.Target).Scan(&raw)
		}
		if e != nil {
			return v, e
		}
		if e = json.Unmarshal([]byte(raw), &ids); e != nil {
			return v, e
		}
		v.Title = s.Target
	}
	a.mu.RLock()
	for _, id := range ids {
		if t, ok := a.tracks[id]; ok {
			v.Tracks = append(v.Tracks, t)
		}
	}
	a.mu.RUnlock()
	if s.Kind == "track" {
		if len(v.Tracks) == 0 {
			return v, sql.ErrNoRows
		}
		t := v.Tracks[0]
		v.Title = t.Name
		if t.Title != "" && t.Title != t.Name {
			v.Title = t.Title + " (" + t.Name + ")"
		}
		v.Description = strings.Join(nonempty(t.Author, strings.ToUpper(t.Format), t.Platform, t.Chip), " · ")
	} else {
		v.Description = fmt.Sprintf("%d композиций · RuneAmp", len(v.Tracks))
	}
	return v, nil
}
func nonempty(parts ...string) []string {
	out := []string{}
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
func cleanSharePNG(raw string) ([]byte, error) {
	if raw == "" {
		return nil, nil
	}
	if len(raw) > base64.StdEncoding.EncodedLen(sharePNGMax) {
		return nil, errors.New("Слишком большое превью")
	}
	b, e := base64.StdEncoding.DecodeString(raw)
	if e != nil {
		return nil, e
	}
	cfg, e := png.DecodeConfig(bytes.NewReader(b))
	if e != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 1200 || cfg.Height > 630 {
		return nil, errors.New("Некорректное PNG-превью")
	}
	im, e := png.Decode(bytes.NewReader(b))
	if e != nil {
		return nil, e
	}
	var out bytes.Buffer
	e = png.Encode(&out, im)
	if e != nil || out.Len() > sharePNGMax {
		return nil, errors.New("Слишком большое превью")
	}
	return out.Bytes(), nil
}
// Shared local skins contain only supported, flat WSZ resources, not arbitrary archive contents.
func cleanSharedSkin(raw string) ([]byte, error) {
	if len(raw) > base64.StdEncoding.EncodedLen(skinLimit) {
		return nil, errors.New("Слишком большой скин")
	}
	b, e := base64.StdEncoding.DecodeString(raw)
	if e != nil || len(b) == 0 || len(b) > skinLimit {
		return nil, errors.New("Некорректный архив скина")
	}
	if e = validateSkin(b); e != nil {
		return nil, e
	}
	z, e := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if e != nil {
		return nil, e
	}
	allowed := map[string]bool{}
	for _, name := range skinAssetNames() {
		allowed[name] = true
	}
	for _, f := range z.File {
		if !allowed[f.Name] || !f.Mode().IsRegular() {
			return nil, errors.New("Недопустимый ресурс скина")
		}
	}
	return b, nil
}

func (a *App) shareCreate(ac *Accounts) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := ac.who(r)
		if id.Role == "guest" {
			fail(w, 401, "Войдите в аккаунт")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 14<<20)
		var p struct {
			Kind, Scope, Target, Skin, Preview, SkinArchive string
			TTL                                int64
		}
		if json.NewDecoder(r.Body).Decode(&p) != nil || !shareSkinPattern.MatchString(p.Skin) || !(p.TTL == 0 || p.TTL == 86400 || p.TTL == 604800) {
			fail(w, 400, "Некорректная ссылка")
			return
		}
		if p.Kind == "track" {
			p.Scope = ""
			if len(p.Target) != 32 {
				fail(w, 400, "Некорректный трек")
				return
			}
		} else if p.Kind == "playlist" {
			if (p.Scope != "personal" && p.Scope != "public") || strings.TrimSpace(p.Target) == "" || len(p.Target) > 120 {
				fail(w, 400, "Некорректный плейлист")
				return
			}
		} else {
			fail(w, 400, "Некорректный тип ссылки")
			return
		}
		now := time.Now().Unix()
		token := make([]byte, 18)
		if _, e := rand.Read(token); e != nil {
			fail(w, 500, "Ошибка генерации ссылки")
			return
		}
		s := shareRecord{Token: base64.RawURLEncoding.EncodeToString(token), Owner: id.Name, Kind: p.Kind, Scope: p.Scope, Target: p.Target, Skin: p.Skin, Created: now}
		if p.TTL > 0 {
			s.Expires = now + p.TTL
		}
		v, e := a.resolveShare(s)
		if e != nil || len(v.Tracks) == 0 {
			fail(w, 404, "Музыка недоступна")
			return
		}
		if strings.HasPrefix(s.Skin, "server:") {
			var visible int
			if a.db.QueryRow("SELECT visible FROM skins WHERE id=?", strings.TrimPrefix(s.Skin, "server:")).Scan(&visible) != nil || visible != 1 {
				s.Skin = "default"
			}
		}
		s.Preview, e = cleanSharePNG(p.Preview)
		if e != nil {
			fail(w, 400, "Некорректное превью")
			return
		}
		var archive []byte
		var archiveID string
		if s.Skin == "shared" {
			archive, e = cleanSharedSkin(p.SkinArchive)
			if e != nil {
				fail(w, 400, e.Error())
				return
			}
			hash := sha256.Sum256(archive)
			archiveID = hex.EncodeToString(hash[:])
			s.Skin = "shared:" + archiveID
		} else if p.SkinArchive != "" {
			fail(w, 400, "Неожиданный архив скина")
			return
		}
		// Store the archive and link atomically. Identical resources are deduplicated.
		tx, e := a.db.Begin()
		if e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		defer tx.Rollback()
		if archiveID != "" {
			if _, e = tx.Exec("INSERT OR IGNORE INTO share_skin_archives(id,archive) SELECT ?,? WHERE (SELECT COALESCE(SUM(length(archive)),0) FROM share_skin_archives)+?<=?", archiveID, archive, len(archive), sharedSkinStorageMax); e != nil {
				fail(w, 500, "Ошибка БД")
				return
			}
			var exists int
			if e = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM share_skin_archives WHERE id=?)", archiveID).Scan(&exists); e != nil || exists != 1 {
				fail(w, 409, "Хранилище общих скинов заполнено")
				return
			}
		}
		// Recheck playlist identity and quotas in the same transaction.
		query := "INSERT INTO shares(token,owner,kind,scope,target,skin,created,expires,preview) SELECT ?,?,?,?,?,?,?,?,? WHERE (SELECT count(*) FROM shares WHERE owner=? AND (expires=0 OR expires>?))<? AND (SELECT count(*) FROM shares WHERE expires=0 OR expires>?)<?"
		args := []any{s.Token, s.Owner, s.Kind, s.Scope, s.Target, s.Skin, s.Created, s.Expires, s.Preview, s.Owner, now, shareLimit, now, shareGlobalLimit}
		if s.Kind == "playlist" {
			if s.Scope == "personal" {
				query += " AND EXISTS(SELECT 1 FROM personal_playlists WHERE owner=? AND name=?)"
				args = append(args, s.Owner, s.Target)
			} else {
				query += " AND EXISTS(SELECT 1 FROM playlists WHERE name=?)"
				args = append(args, s.Target)
			}
		}
		res, e := tx.Exec(query, args...)
		if e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		n, e := res.RowsAffected()
		if e != nil || n == 0 {
			fail(w, 409, "Лимит ссылок или плейлист больше недоступен")
			return
		}
		// Expired previews no longer need disk space.
		if _, e = tx.Exec("DELETE FROM shares WHERE expires>0 AND expires<=?", now); e != nil || tx.Commit() != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		s.URL = shareOrigin(r) + "/s/" + s.Token
		respond(w, s)
	}
}
func (a *App) shareList(ac *Accounts) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := ac.who(r)
		if id.Role == "guest" {
			fail(w, 401, "Войдите в аккаунт")
			return
		}
		q := "SELECT token,owner,kind,scope,target,skin,created,expires FROM shares WHERE (expires=0 OR expires>?)"
		args := []any{time.Now().Unix()}
		if id.Role != "admin" || r.URL.Query().Get("all") != "1" {
			q += " AND owner=?"
			args = append(args, id.Name)
		}
		rows, e := a.db.Query(q+" ORDER BY created DESC LIMIT 2000", args...)
		if e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		defer rows.Close()
		out := []shareRecord{}
		for rows.Next() {
			var s shareRecord
			if rows.Scan(&s.Token, &s.Owner, &s.Kind, &s.Scope, &s.Target, &s.Skin, &s.Created, &s.Expires) != nil {
				fail(w, 500, "Ошибка БД")
				return
			}
			s.URL = shareOrigin(r) + "/s/" + s.Token
			out = append(out, s)
		}
		if rows.Err() != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		respond(w, out)
	}
}
func (a *App) shareRevoke(ac *Accounts) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := ac.who(r)
		if id.Role == "guest" {
			fail(w, 401, "Войдите в аккаунт")
			return
		}
		q := "DELETE FROM shares WHERE token=?"
		args := []any{r.PathValue("token")}
		if id.Role != "admin" {
			q += " AND owner=?"
			args = append(args, id.Name)
		}
		res, e := a.db.Exec(q, args...)
		if e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		n, e := res.RowsAffected()
		if e != nil || n == 0 {
			fail(w, 404, "Ссылка не найдена")
			return
		}
		respond(w, map[string]bool{"ok": true})
	}
}
func (a *App) shareGet(w http.ResponseWriter, r *http.Request) {
	s, e := a.readShare(r.PathValue("token"))
	if e != nil {
		fail(w, 404, "Ссылка недоступна")
		return
	}
	v, e := a.resolveShare(s)
	if e != nil {
		fail(w, 404, "Музыка недоступна")
		return
	}
	respond(w, v)
}
func (a *App) sharedSkin(w http.ResponseWriter, r *http.Request) {
	s, e := a.readShare(r.PathValue("token"))
	if e != nil || !strings.HasPrefix(s.Skin, "shared:") {
		http.NotFound(w, r)
		return
	}
	if _, e = a.resolveShare(s); e != nil {
		http.NotFound(w, r)
		return
	}
	var b []byte
	if e = a.db.QueryRow("SELECT a.archive FROM share_skin_archives a JOIN shares s ON s.skin='shared:'||a.id WHERE s.token=? AND (s.expires=0 OR s.expires>?)", s.Token, time.Now().Unix()).Scan(&b); e != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", "attachment; filename=skin.wsz")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(b)
}

func shareOrigin(r *http.Request) string {
	if base := strings.TrimRight(os.Getenv("RUNEAMP_PUBLIC_URL"), "/"); base != "" {
		if u, e := url.Parse(base); e == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && (u.Path == "" || u.Path == "/") {
			return base
		}
	}
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" || os.Getenv("RUNEAMP_SECURE_COOKIE") == "1" {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}
func (a *App) sharePage(web string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
		w.Header().Set("Referrer-Policy", "no-referrer")
		s, e := a.readShare(r.PathValue("token"))
		if e != nil {
			http.Error(w, "Ссылка недоступна", 404)
			return
		}
		v, e := a.resolveShare(s)
		if e != nil {
			http.Error(w, "Музыка недоступна", 404)
			return
		}
		raw, e := os.ReadFile(filepath.Join(web, "index.html"))
		if e != nil {
			http.Error(w, "RuneAmp unavailable", 500)
			return
		}
		base := shareOrigin(r) + "/s/" + s.Token
		meta := "<title>" + html.EscapeString(v.Title) + " · RuneAmp</title>"
		for _, p := range [][2]string{{"og:type", "website"}, {"og:site_name", "RuneAmp"}, {"og:title", v.Title}, {"og:description", v.Description}, {"og:url", base}, {"og:image", base + "/preview.png"}, {"og:image:type", "image/png"}, {"twitter:card", "summary_large_image"}} {
			meta += `<meta property="` + p[0] + `" content="` + html.EscapeString(p[1]) + `">`
		}
		// Assets generated by Vite use root-relative URLs.
		body := strings.Replace(string(raw), "<title>RuneAmp</title>", meta, 1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(body))
	}
}
func (a *App) shareImage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	s, e := a.readShare(r.PathValue("token"))
	if e != nil {
		http.NotFound(w, r)
		return
	}
	if _, e = a.resolveShare(s); e != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	if len(s.Preview) > 0 {
		_, _ = w.Write(s.Preview)
		return
	}
	// Dependency-free fallback if a client did not supply an image.
	im := image.NewRGBA(image.Rect(0, 0, 1200, 630))
	fill := func(x, y, ww, hh int, c color.RGBA) {
		draw.Draw(im, image.Rect(x, y, x+ww, y+hh), &image.Uniform{C: c}, image.Point{}, draw.Src)
	}
	fill(0, 0, 1200, 630, color.RGBA{31, 35, 30, 255})
	fill(120, 100, 960, 430, color.RGBA{58, 62, 55, 255})
	fill(150, 145, 900, 165, color.RGBA{12, 18, 14, 255})
	for i, h := range []int{45, 95, 140, 110, 65, 125, 75, 105, 50} {
		fill(175+i*42, 285-h, 25, h, color.RGBA{232, 172, 78, 255})
	}
	for i := 0; i < 5; i++ {
		fill(155+i*115, 360, 95, 90, color.RGBA{140, 144, 133, 255})
	}
	_ = png.Encode(w, im)
}
