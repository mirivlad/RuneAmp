package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	_ "modernc.org/sqlite"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type MetadataOrigin struct {
	ID      int64  `json:"id"`
	URL     string `json:"url"`
	Updated int64  `json:"updated"`
	Method  string `json:"method"`
}
type Track struct {
	LicenseCredit   string                    `json:"licenseCredit,omitempty"`
	License         string                    `json:"license,omitempty"`
	ListenerAllowed bool                      `json:"listenerAllowed"`
	PublicAllowed   bool                      `json:"publicAllowed"`
	MetadataOrigins map[string]MetadataOrigin `json:"metadataOrigins,omitempty"`
	Metadata
	ID          string `json:"id"`
	Name        string `json:"name"`
	Path        string `json:"path"`
	Source      string `json:"source"`
	Format      string `json:"format"`
	Size        int64  `json:"size"`
	Mode        string `json:"mode"`
	Songs       int    `json:"songs,omitempty"`
	DefaultSong int    `json:"defaultSong,omitempty"`
	Song        int    `json:"song,omitempty"`
	SIDSeconds  int    `json:"sidSeconds,omitempty"`
}
type Playlist struct {
	Name string   `json:"name"`
	IDs  []string `json:"ids"`
}
type App struct {
	dataDir            string
	claimsEnabled      bool
	rightsMailWake     chan struct{}
	rightsLookupMu     sync.Mutex
	rightsCatalogMu    sync.Mutex
	rightsCatalogJob   rightsCatalogJob
	rightsSearchMu     sync.Mutex
	rightsSearchCancel context.CancelFunc
	rightsSearchRateMu sync.Mutex
	rightsSearchRate   rightsStageRate
	rightsCopyMu       sync.Mutex
	accounts           *Accounts
	rightsEnabled      bool
	roots              map[string]*os.Root
	mu                 sync.RWMutex
	scanMu             sync.Mutex
	zxMu               sync.Mutex
	zxCancel           context.CancelFunc
	zxStop             string
	archiveMu          sync.Mutex
	archiveJob         *archiveJob
	duplicateMu        sync.Mutex
	duplicateJob       *duplicateJob
	tracks             map[string]Track
	db                 *sql.DB
	slots              chan struct{}
	uploadSlots        chan struct{}
	musicWritable      bool
	pathIDs            map[string]string
}

const maxUpload = 256 << 20

func aySizeLimit(ext string) int64 {
	switch ext {
	case "pt3", "ts":
		return 131088
	case "psg", "ym", "vtx":
		return 2 << 20
	default:
		return 65536
	}
}

func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}
func trackID(source, path string) string {
	sum := sha256.Sum256([]byte(source + "\x00" + path))
	return hex.EncodeToString(sum[:16])
}
func makeTrack(source, path string, size int64) (Track, bool) {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
	mode, ok := formats[ext]
	if !ok || size <= 0 || (mode == "ay" && size > aySizeLimit(ext)) || (mode == "sid" && size > 65536+126) {
		return Track{}, false
	}
	return Track{ID: trackID(source, path), Name: filepath.Base(path), Path: path, Source: source, Format: ext, Size: size, Mode: mode}, true
}
func (a *App) scan() error {
	a.scanMu.Lock()
	defer a.scanMu.Unlock()
	next := map[string]Track{}
	for source, root := range a.roots {
		err := fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.Type()&os.ModeSymlink != 0 {
				return nil
			}
			if d.IsDir() {
				if path != "." && strings.HasPrefix(d.Name(), ".") {
					return fs.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() || strings.HasPrefix(d.Name(), ".") {
				return nil
			}
			info, e := d.Info()
			if e != nil {
				return e
			}
			if t, ok := makeTrack(source, path, info.Size()); ok {
				t = extractMetadata(classifyAY(t, root, path), root, path)
				t = a.resolveID(t)
				next[t.ID] = t
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	if e := a.pruneZXChanged(next); e != nil {
		return e
	}
	a.mu.Lock()
	a.tracks = next
	a.mu.Unlock()
	return nil
}
func respond(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, status int, s string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": s})
}
func (a *App) library(w http.ResponseWriter, r *http.Request) {
	a.mu.RLock()
	ts := make([]Track, 0, len(a.tracks))
	for _, t := range a.tracks {
		ts = append(ts, t)
	}
	a.mu.RUnlock()
	ts, ok := a.filterRequestRights(w, r, ts)
	if !ok {
		return
	}
	if err := a.applyMetadata(ts); err != nil {
		log.Print(err)
		fail(w, 500, "Ошибка метаданных")
		return
	}
	sort.Slice(ts, func(i, j int) bool {
		if ts[i].Source != ts[j].Source {
			return ts[i].Source < ts[j].Source
		}
		return strings.ToLower(ts[i].Path) < strings.ToLower(ts[j].Path)
	})
	respond(w, ts)
}
func (a *App) rescan(w http.ResponseWriter, r *http.Request) {
	if err := a.scan(); err != nil {
		log.Print(err)
		fail(w, 500, "Ошибка сканирования")
		return
	}
	if r.URL.Query().Get("summary") == "1" {
		a.libraryTree(w, r)
		return
	}
	a.library(w, r)
}
func (a *App) get(id string) (Track, *os.File, error) {
	a.mu.RLock()
	t, ok := a.lookupTrackLocked(id)
	a.mu.RUnlock()
	if !ok {
		return t, nil, os.ErrNotExist
	}
	f, err := a.roots[t.Source].Open(t.Path)
	if err != nil {
		return t, nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		return t, nil, os.ErrNotExist
	}
	return t, f, nil
}
func (a *App) media(w http.ResponseWriter, r *http.Request) {
	t, f, err := a.get(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	if !a.mayServe(r, t, f) {
		http.NotFound(w, r)
		return
	}
	st, err := f.Stat()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if t.Mode == "sid" && st.Size() > 65536+126 {
		fail(w, 400, "SID слишком большой")
		return
	}
	if t.Mode == "ay" {
		if st.Size() > aySizeLimit(t.Format) {
			fail(w, 400, "Модуль слишком большой")
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
	} else {
		types := map[string]string{"mp3": "audio/mpeg", "flac": "audio/flac", "wav": "audio/wav", "ogg": "audio/ogg", "opus": "audio/ogg", "m4a": "audio/mp4"}
		if v := types[t.Format]; v != "" {
			w.Header().Set("Content-Type", v)
		} else {
			w.Header().Set("Content-Type", "application/octet-stream")
		}
	}
	http.ServeContent(w, r, t.Name, st.ModTime(), f)
}
func (a *App) stream(w http.ResponseWriter, r *http.Request) {
	t, f, err := a.get(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	if !a.mayServe(r, t, f) {
		http.NotFound(w, r)
		return
	}
	if t.Mode == "ay" || t.Mode == "sid" {
		fail(w, 400, "Этот формат воспроизводится в браузере")
		return
	}
	select {
	case a.slots <- struct{}{}:
		defer func() { <-a.slots }()
	default:
		fail(w, 503, "Все декодеры заняты")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Minute)
	defer cancel()
	song, err := a.validatedSong(t, f)
	if err != nil {
		fail(w, 422, "Некорректный подтрек")
		return
	}
	args := []string{"-nostdin", "-v", "error", "-protocol_whitelist", "file,pipe", "-threads", "1"}
	if t.Mode == "module" {
		args = append(args, "-f", "libopenmpt")
	} else if t.Mode == "gme" {
		args = append(args, "-f", "libgme", "-track_index", strconv.Itoa(song-1))
	} else {
		// Do not let a renamed playlist or manifest select an arbitrary demuxer.
		demuxers := map[string]string{"mp3": "mp3", "flac": "flac", "wav": "wav", "ogg": "ogg", "opus": "ogg", "m4a": "mov", "aac": "aac", "aiff": "aiff", "wma": "asf"}
		demuxer, ok := demuxers[t.Format]
		if !ok {
			fail(w, 400, "Неизвестный формат")
			return
		}
		args = append(args, "-f", demuxer)
	}
	limit := "1800"
	if t.Mode == "gme" {
		// libgme may render indefinitely even when its demuxer reports a
		// finite track duration. Probe the same descriptor, not a path.
		limit = gmeStreamLimit(ctx, f, song-1)
	}
	args = append(args, "-i", "/proc/self/fd/3", "-map", "0:a:0", "-vn", "-t", limit, "-ac", "2", "-ar", "44100", "-c:a", "libmp3lame", "-b:a", "192k", "-f", "mp3", "pipe:1")
	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	cmd.ExtraFiles = []*os.File{f}
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		fail(w, 500, "Decoder unavailable")
		return
	}
	if err = cmd.Start(); err != nil {
		fail(w, 503, "FFmpeg недоступен")
		return
	}
	defer func() { cancel(); cmd.Wait() }()
	buf := make([]byte, 8192)
	n, err := pipe.Read(buf)
	if n == 0 {
		fail(w, 422, "Не удалось декодировать файл")
		return
	}
	w.Header().Set("Content-Type", "audio/mpeg")
	w.Header().Set("Cache-Control", "no-store")
	if _, e := w.Write(buf[:n]); e != nil {
		return
	}
	if err == nil {
		io.Copy(w, pipe)
	}
}
func (a *App) upload(w http.ResponseWriter, r *http.Request) {
	select {
	case a.uploadSlots <- struct{}{}:
		defer func() { <-a.uploadSlots }()
	default:
		fail(w, 503, "Загрузка занята")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload+65536)
	mr, e := r.MultipartReader()
	if e != nil {
		fail(w, 400, "Ожидается multipart")
		return
	}
	part, e := mr.NextPart()
	if e != nil {
		fail(w, 400, "Нет файла")
		return
	}
	defer part.Close()
	name := part.FileName()
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") || strings.HasPrefix(name, ".") || len(name) > 240 {
		fail(w, 400, "Некорректное имя")
		return
	}
	source, allowed := a.uploadSource(r)
	if !allowed {
		fail(w, 403, "Хранилище только для чтения")
		return
	}
	dir := r.URL.Query().Get("dir")
	if dir == "" {
		dir = "."
	}
	if !validDirectory(dir) {
		fail(w, 400, "Некорректная папка")
		return
	}

	root := a.roots[source]
	if !safeDirectory(root, dir) {
		fail(w, 400, "Папка не существует или недоступна")
		return
	}
	name = filepath.ToSlash(filepath.Join(dir, name))
	t, ok := makeTrack(source, name, 1)
	if !ok {
		fail(w, 400, "Неподдерживаемый формат")
		return
	}
	tempName := filepath.Join(dir, ".upload-"+fmt.Sprint(time.Now().UnixNano()))
	temp, err := root.OpenFile(tempName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		fail(w, 500, "Хранилище недоступно")
		return
	}
	tmp := tempName
	defer root.Remove(tmp)
	limit := int64(maxUpload)
	if t.Mode == "ay" {
		limit = aySizeLimit(t.Format)
	} else if t.Mode == "sid" {
		limit = 65536 + 126
	}
	n, err := io.Copy(temp, io.LimitReader(part, limit+1))
	closeErr := temp.Close()
	if err != nil || closeErr != nil || n == 0 || n > limit {
		fail(w, 400, "Пустой, слишком большой или повреждённый файл")
		return
	}
	// Serialize publication with scans, then publish without overwriting an existing track.
	a.scanMu.Lock()
	defer a.scanMu.Unlock()
	if err = root.Link(tmp, name); err != nil {
		if errors.Is(err, fs.ErrExist) {
			fail(w, 409, "Файл уже существует")
			return
		}
		fail(w, 500, "Не удалось сохранить файл")
		return
	}
	t, _ = makeTrack(source, name, n)
	t = extractMetadata(classifyAY(t, root, name), root, name)
	t = a.resolveID(t)
	a.mu.Lock()
	a.tracks[t.ID] = t
	a.mu.Unlock()
	respond(w, t)
}
func (a *App) playlists(w http.ResponseWriter, r *http.Request) {
	rows, e := a.db.Query("SELECT name,ids FROM playlists ORDER BY name")
	if e != nil {
		fail(w, 500, "Database error")
		return
	}
	defer rows.Close()
	out := []Playlist{}
	for rows.Next() {
		var p Playlist
		var raw string
		if rows.Scan(&p.Name, &raw) != nil || json.Unmarshal([]byte(raw), &p.IDs) != nil {
			fail(w, 500, "Database error")
			return
		}
		out = append(out, p)
	}
	if rows.Err() != nil {
		fail(w, 500, "Database error")
		return
	}
	rows.Close()
	if a.rightsEnabled && !a.isRightsAdmin(r) {
		// Resolve only the IDs actually referenced by public playlists, preserving
		// ordering and virtual subsongs. New exact copies blocked by hash are hidden.
		candidates := []Track{}
		seen := map[string]bool{}
		a.mu.RLock()
		for _, p := range out {
			for _, id := range p.IDs {
				base, _, ok := splitSongID(id)
				if ok && !seen[base] {
					if t, exists := a.tracks[base]; exists {
						candidates = append(candidates, t)
						seen[base] = true
					}
				}
			}
		}
		a.mu.RUnlock()
		allowed, e := a.filterRightsRole(candidates, a.rightsRole(r))
		if e != nil {
			fail(w, 500, "Ошибка политики публикации")
			return
		}
		ids := map[string]bool{}
		for _, t := range allowed {
			ids[t.ID] = true
		}
		for i := range out {
			visible := []string{}
			for _, id := range out[i].IDs {
				base, _, ok := splitSongID(id)
				if ok && ids[base] {
					visible = append(visible, id)
				}
			}
			out[i].IDs = visible
		}
	}
	respond(w, out)
}
func (a *App) savePlaylist(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxPlaylistBody)
	var p Playlist
	if json.NewDecoder(r.Body).Decode(&p) != nil || strings.TrimSpace(p.Name) == "" || len(p.Name) > 120 {
		fail(w, 400, "Некорректный плейлист")
		return
	}
	for _, id := range p.IDs {
		if !validTrackID(id) {
			fail(w, 400, "Invalid track ID")
			return
		}
	}
	raw, _ := json.Marshal(p.IDs)
	if _, e := a.db.Exec("INSERT INTO playlists(name,ids) VALUES(?,?) ON CONFLICT(name) DO UPDATE SET ids=excluded.ids", p.Name, string(raw)); e != nil {
		fail(w, 500, "Database error")
		return
	}
	respond(w, p)
}
func (a *App) deletePlaylist(w http.ResponseWriter, r *http.Request) {
	if _, e := a.db.Exec("DELETE FROM playlists WHERE name=?", r.URL.Query().Get("name")); e != nil {
		fail(w, 500, "Database error")
		return
	}
	respond(w, map[string]bool{"ok": true})
}
func guard(next http.Handler, user, pass string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self'; media-src 'self' blob:; img-src 'self' data:; worker-src 'self' blob:; frame-src 'self'; connect-src 'self'; frame-ancestors 'none'; object-src 'none'; base-uri 'self'")
		// MilkDrop equations require dynamic evaluation; isolate it in an opaque-origin sandbox.
		if r.URL.Path == "/milkdrop.html" {
			w.Header().Del("X-Frame-Options")
			w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self' 'unsafe-eval'; style-src 'self'; img-src data: blob:; connect-src 'none'; frame-ancestors 'self'; base-uri 'none'; form-action 'none'; sandbox allow-scripts")
		}
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			w.Header().Set("Access-Control-Allow-Origin", "null")
		}
		if r.URL.Path == "/healthz" {
			w.Write([]byte("ok"))
			return
		}
		if pass != "" {
			u, p, ok := r.BasicAuth()
			uh, ph := sha256.Sum256([]byte(u)), sha256.Sum256([]byte(p))
			eu, ep := sha256.Sum256([]byte(user)), sha256.Sum256([]byte(pass))
			if !ok || subtle.ConstantTimeCompare(uh[:], eu[:])&subtle.ConstantTimeCompare(ph[:], ep[:]) != 1 {
				w.Header().Set("WWW-Authenticate", `Basic realm="RuneAmp", charset="UTF-8"`)
				w.WriteHeader(401)
				return
			}
		}
		if r.Method != "GET" && r.Method != "HEAD" && r.Header.Get("X-RuneAmp-Request") != "1" {
			fail(w, 403, "Missing request header")
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}
func main() {
	pass := os.Getenv("RUNEAMP_PASSWORD")
	if pass == "" {
		log.Fatal("Set RUNEAMP_PASSWORD for administrator access")
	}
	data := env("RUNEAMP_DATA", "/data")
	uploads := env("RUNEAMP_UPLOADS", "/uploads")
	music := env("RUNEAMP_MUSIC", "/music")
	for _, p := range []string{data, uploads} {
		if e := os.MkdirAll(p, 0700); e != nil {
			log.Fatal(e)
		}
	}
	roots := map[string]*os.Root{}
	for k, p := range map[string]string{"music": music, "uploads": uploads} {
		root, e := os.OpenRoot(p)
		if e != nil {
			log.Fatal(e)
		}
		defer root.Close()
		roots[k] = root
	}
	db, e := sql.Open("sqlite", filepath.Join(data, "runeamp.db"))
	if e != nil {
		log.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, e = db.Exec("CREATE TABLE IF NOT EXISTS playlists(name TEXT PRIMARY KEY, ids TEXT NOT NULL)"); e != nil {
		log.Fatal(e)
	}
	a := &App{dataDir: data, roots: roots, db: db, slots: make(chan struct{}, 2), uploadSlots: make(chan struct{}, 2), musicWritable: os.Getenv("RUNEAMP_MUSIC_WRITABLE") == "1"}
	accounts, err := newAccounts(db, env("RUNEAMP_USER", "admin"), pass)
	if err != nil {
		log.Fatal(err)
	}
	a.accounts = accounts
	if e = a.initRights(); e != nil {
		log.Fatal(e)
	}
	if e = a.initClaims(); e != nil {
		log.Fatal(e)
	}
	if e = a.initIDs(); e != nil {
		log.Fatal(e)
	}
	if e = a.initMetadata(); e != nil {
		log.Fatal(e)
	}
	if e = a.initStations(); e != nil {
		log.Fatal(e)
	}
	if e = a.initShares(); e != nil {
		log.Fatal(e)
	}
	if e = a.initSkins(); e != nil {
		log.Fatal(e)
	}
	if e = a.initThemes(); e != nil {
		log.Fatal(e)
	}
	if e = a.scan(); e != nil {
		log.Fatal(e)
	}
	if e = a.initRightsSearch(); e != nil {
		log.Fatal(e)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/admin/rights/search", accounts.require("admin", a.rightsSearchControl))
	mux.HandleFunc("POST /api/admin/rights/search", accounts.require("admin", a.rightsSearchControl))
	mux.HandleFunc("GET /api/admin/rights/search/review", accounts.require("admin", a.rightsSearchReview))
	mux.HandleFunc("GET /api/admin/music-access", accounts.require("admin", a.musicAccessPolicy))
	mux.HandleFunc("PUT /api/admin/music-access", accounts.require("admin", a.musicAccessPolicy))
	mux.HandleFunc("PATCH /api/admin/music-access/tracks", accounts.require("admin", a.musicAccessTracks))
	mux.HandleFunc("GET /api/admin/rights/folder", accounts.require("admin", a.folderRights))
	mux.HandleFunc("PUT /api/admin/rights/folder", accounts.require("admin", a.folderRights))
	mux.HandleFunc("GET /api/admin/rights/policy", accounts.require("admin", a.rightsPolicy))
	mux.HandleFunc("PUT /api/admin/rights/policy", accounts.require("admin", a.rightsPolicy))
	mux.HandleFunc("PATCH /api/admin/rights", accounts.require("admin", a.rightsEdit))
	mux.HandleFunc("POST /api/admin/rights/details", accounts.require("admin", a.rightsDetails))
	mux.HandleFunc("POST /api/admin/rights/candidates", accounts.require("admin", a.rightsCandidates))
	mux.HandleFunc("POST /api/admin/rights/external", accounts.require("admin", a.rightsExternal))
	mux.HandleFunc("GET /api/admin/rights/providers", accounts.require("admin", a.rightsProvidersView))
	mux.HandleFunc("PUT /api/admin/rights/providers", accounts.require("admin", a.rightsProvidersView))
	mux.HandleFunc("POST /api/admin/rights/catalog", accounts.require("admin", a.rightsCatalogImport))
	mux.HandleFunc("GET /api/admin/rights/catalog", accounts.require("admin", a.rightsCatalogStatus))
	for _, method := range []string{"GET", "POST", "DELETE"} {
		mux.HandleFunc(method+" /api/admin/rights/author-grants", accounts.require("admin", a.rightsAuthorGrants))
		mux.HandleFunc(method+" /api/admin/rights/author-sites", accounts.require("admin", a.authorSitesAPI))
	}

	for _, method := range []string{"GET", "POST", "DELETE"} {
		mux.HandleFunc(method+" /api/admin/rights/trusted", accounts.require("admin", a.trustedManifestAPI))
	}
	mux.HandleFunc("POST /api/rights/claims", a.submitClaim)
	mux.HandleFunc("GET /api/admin/rights/claims", accounts.require("admin", a.rightsClaims))
	mux.HandleFunc("GET /api/admin/rights/summary", accounts.require("admin", a.rightsSummary))
	mux.HandleFunc("PATCH /api/admin/rights/claims", accounts.require("admin", a.resolveClaim))
	mux.HandleFunc("POST /api/admin/rights/claims/copies", accounts.require("admin", a.claimCopies))
	mux.HandleFunc("POST /api/admin/rights/claims/release", accounts.require("admin", a.releaseClaim))
	mux.HandleFunc("GET /api/library", a.library)
	mux.HandleFunc("POST /api/library/resolve", a.resolveTracks)
	mux.HandleFunc("GET /api/library/info/{id}", a.trackInfo)
	mux.HandleFunc("POST /api/library/query", a.queryLibrary)
	mux.HandleFunc("GET /api/library/tree", a.libraryTree)
	mux.HandleFunc("GET /api/library/groups", a.libraryGroups)
	mux.HandleFunc("POST /api/library/personal-radio", a.personalRadio)
	mux.HandleFunc("POST /api/admin/library/paths", accounts.require("admin", a.libraryPaths))
	mux.HandleFunc("POST /api/admin/stations/preview", accounts.require("admin", a.stationPreview))
	mux.HandleFunc("GET /api/admin/stations/counts", accounts.require("admin", a.stationCounts))
	mux.HandleFunc("GET /api/admin/stations/groups", accounts.require("admin", a.stationGroups))
	mux.HandleFunc("GET /api/stations/{id}/tracks", a.stationTracks)
	mux.HandleFunc("POST /api/stations/{id}/start", a.stationStart)
	mux.HandleFunc("GET /api/formats", formatCatalog)
	mux.HandleFunc("PUT /api/admin/stations/order", accounts.require("admin", a.stationOrder))
	mux.HandleFunc("GET /api/stations", a.stationList(false))
	mux.HandleFunc("GET /api/admin/stations", accounts.require("admin", a.stationList(true)))
	mux.HandleFunc("PUT /api/admin/stations", accounts.require("admin", a.stationSave))
	mux.HandleFunc("DELETE /api/admin/stations/{id}", accounts.require("admin", a.stationDelete))

	mux.HandleFunc("GET /api/admin/zxart", accounts.require("admin", a.zxStatus))
	mux.HandleFunc("POST /api/admin/zxart", accounts.require("admin", a.zxControl))
	mux.HandleFunc("GET /api/admin/zxart/matches", accounts.require("admin", a.zxMatches))
	mux.HandleFunc("GET /api/admin/zxart/review", accounts.require("admin", a.zxReview))
	mux.HandleFunc("POST /api/admin/zxart/bulk", accounts.require("admin", a.zxBulkApprove))
	mux.HandleFunc("POST /api/admin/zxart/approve", accounts.require("admin", a.zxApprove))
	mux.HandleFunc("PATCH /api/admin/metadata", accounts.require("admin", a.updateMetadata))
	mux.HandleFunc("POST /api/admin/check-audio/{id}", accounts.require("admin", a.checkAudio))
	mux.HandleFunc("GET /api/admin/duplicates", accounts.require("admin", a.duplicateStatus))
	mux.HandleFunc("POST /api/admin/duplicates", accounts.require("admin", a.duplicateStart))
	mux.HandleFunc("DELETE /api/admin/duplicates", accounts.require("admin", a.duplicateCancel))
	mux.HandleFunc("POST /api/rescan", accounts.require("admin", a.rescan))
	mux.HandleFunc("GET /api/media/{id}", a.media)
	mux.HandleFunc("GET /api/stream/{id}", a.stream)
	mux.HandleFunc("POST /api/upload", accounts.require("admin", a.upload))
	mux.HandleFunc("POST /api/import-zip", accounts.require("admin", a.importZIP))
	mux.HandleFunc("POST /api/import-archive", accounts.require("admin", a.importZIP))
	mux.HandleFunc("GET /api/admin/archive-import", accounts.require("admin", a.archiveStatus))
	mux.HandleFunc("DELETE /api/admin/archive-import/{id}", accounts.require("admin", a.archiveCancel))
	mux.HandleFunc("GET /api/playlists", a.playlists)
	mux.HandleFunc("POST /api/playlists/append", a.appendPlaylist(accounts, true))
	mux.HandleFunc("POST /api/personal-playlists/append", a.appendPlaylist(accounts, false))
	mux.HandleFunc("POST /api/admin/move", accounts.require("admin", a.moveEntry))
	mux.HandleFunc("GET /api/theme", a.activeTheme)
	mux.HandleFunc("GET /api/admin/themes", accounts.require("admin", a.themeList))
	mux.HandleFunc("POST /api/admin/themes", accounts.require("admin", a.themeUpload))
	mux.HandleFunc("PUT /api/admin/themes/active", accounts.require("admin", a.themeApply))
	mux.HandleFunc("DELETE /api/admin/themes/{id}", accounts.require("admin", a.themeDelete))
	mux.HandleFunc("GET /api/skins", a.skinList(false))
	mux.HandleFunc("GET /api/skins/{id}", a.skinDownload(false))
	mux.HandleFunc("GET /api/admin/skins", accounts.require("admin", a.skinList(true)))
	mux.HandleFunc("POST /api/admin/skins", accounts.require("admin", a.skinUpload))
	mux.HandleFunc("GET /api/admin/skins/{id}", accounts.require("admin", a.skinDownload(true)))
	mux.HandleFunc("PUT /api/admin/skins/{id}", accounts.require("admin", a.skinUpdate))
	mux.HandleFunc("DELETE /api/admin/skins/{id}", accounts.require("admin", a.skinDelete))
	mux.HandleFunc("PUT /api/playlists", accounts.require("admin", a.savePlaylist))
	mux.HandleFunc("PATCH /api/playlists", accounts.require("admin", renamePlaylist(a.db, accounts, true)))
	mux.HandleFunc("PATCH /api/personal-playlists", accounts.require("listener", renamePlaylist(a.db, accounts, false)))
	mux.HandleFunc("DELETE /api/playlists", accounts.require("admin", a.deletePlaylist))
	mux.HandleFunc("GET /api/registration", accounts.registrationInfo)
	mux.HandleFunc("POST /api/registration/challenge", accounts.issueCaptcha)
	mux.HandleFunc("GET /api/registration/challenge/{id}/{kind}", accounts.captchaMedia)
	mux.HandleFunc("POST /api/registration/verify-email", accounts.verifyEmail)
	mux.HandleFunc("POST /api/registration/resend-email", accounts.resendEmail)
	mux.HandleFunc("GET /api/admin/registration", accounts.require("admin", accounts.registrationConfig))
	mux.HandleFunc("PUT /api/admin/registration", accounts.require("admin", accounts.registrationConfig))
	mux.HandleFunc("GET /api/admin/users", accounts.require("admin", accounts.users))
	mux.HandleFunc("PATCH /api/admin/users", accounts.require("admin", accounts.users))
	mux.HandleFunc("GET /api/admin/users/summary", accounts.require("admin", accounts.registrationSummary))
	for _, method := range []string{"GET", "POST", "DELETE"} {
		mux.HandleFunc(method+" /api/admin/invites", accounts.require("admin", accounts.invites))
	}
	mux.HandleFunc("GET /api/me", accounts.me)
	mux.HandleFunc("POST /api/login", func(w http.ResponseWriter, r *http.Request) { accounts.auth(w, r, false) })
	mux.HandleFunc("POST /api/register", func(w http.ResponseWriter, r *http.Request) { accounts.auth(w, r, true) })
	mux.HandleFunc("POST /api/logout", accounts.logout)
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		mux.HandleFunc(method+" /api/personal-playlists", accounts.require("listener", accounts.personal))
	}
	mux.HandleFunc("DELETE /api/admin/entry", accounts.require("admin", a.deleteEntry))
	mux.HandleFunc("GET /api/admin/folder", accounts.require("admin", a.folderContents))
	mux.HandleFunc("GET /api/admin/folders", accounts.require("admin", a.folders))
	mux.HandleFunc("POST /api/admin/folders", accounts.require("admin", a.mkdir))
	web := env("RUNEAMP_WEB", "/app/web")
	mux.HandleFunc("POST /api/shares", accounts.require("listener", a.shareCreate(accounts)))
	mux.HandleFunc("GET /api/shares", accounts.require("listener", a.shareList(accounts)))
	mux.HandleFunc("DELETE /api/shares/{token}", accounts.require("listener", a.shareRevoke(accounts)))
	mux.HandleFunc("GET /api/shares/{token}", a.shareGet)
	mux.HandleFunc("GET /s/{token}", a.sharePage(web))
	mux.HandleFunc("GET /s/{token}/preview.png", a.shareImage)

	for _, path := range []string{"/playlists", "/library", "/radio", "/favorites", "/recent"} {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, filepath.Join(web, "index.html")) })
	}
	mux.HandleFunc("GET /admin", func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, filepath.Join(web, "index.html")) })
	mux.Handle("/", http.FileServer(http.Dir(web)))
	server := &http.Server{Addr: env("RUNEAMP_LISTEN", ":8080"), Handler: guard(mux, "", ""), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 10 * time.Minute, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32768}
	a.startRightsMail()
	accounts.startRegistrationMail()
	accounts.startEmailVerification()
	// License searches are no longer resumed at startup.
	log.Printf("RuneAmp listening on %s", server.Addr)
	log.Fatal(server.ListenAndServe())
}
