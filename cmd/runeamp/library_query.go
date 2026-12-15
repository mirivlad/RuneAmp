package main

import (
	"encoding/json"
	"io"
	"math/rand"
	"net/http"
	"sort"
	"strings"
)

func (a *App) trackSnapshot() []Track {
	a.mu.RLock()
	defer a.mu.RUnlock()
	ts := make([]Track, 0, len(a.tracks))
	for _, t := range a.tracks {
		ts = append(ts, t)
	}
	return ts
}
func sortTracks(ts []Track) {
	sort.Slice(ts, func(i, j int) bool {
		a, b := ts[i], ts[j]
		if a.Source != b.Source {
			return a.Source < b.Source
		}
		x, y := strings.ToLower(a.Path), strings.ToLower(b.Path)
		if x != y {
			return x < y
		}
		return a.ID < b.ID
	})
}
func readQuery(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		fail(w, 400, "Некорректный запрос")
		return false
	}
	return true
}
func (a *App) resolveTracks(w http.ResponseWriter, r *http.Request) {
	var ids []string
	if !readQuery(w, r, &ids, maxPlaylistBody) {
		return
	}
	if len(ids) > 500000 {
		fail(w, 400, "Слишком много идентификаторов")
		return
	}
	// Resolve physical IDs once; keep the requested order and virtual subsongs.
	ts := make([]Track, 0, len(ids))
	seen := map[string]bool{}
	a.mu.RLock()
	for _, id := range ids {
		base, _, ok := splitSongID(id)
		if ok && !seen[base] {
			if t, exists := a.tracks[base]; exists {
				seen[base] = true
				ts = append(ts, t)
			}
		}
	}
	a.mu.RUnlock()
	ts, ok := a.filterRequestRights(w, r, ts)
	if !ok {
		return
	}
	if e := a.applyMetadata(ts); e != nil {
		fail(w, 500, "Ошибка метаданных")
		return
	}
	compressedJSON(w, r, ts)
}
func trackParent(t Track) string {
	i := strings.LastIndex(t.Path, "/")
	if i < 0 {
		return ""
	}
	return t.Path[:i]
}
func queryNorm(s string) string { return strings.ToLower(strings.TrimSpace(s)) }
func trackField(t Track, k string) string {
	switch k {
	case "license":
		return t.License
	case "author":
		return t.Author
	case "format":
		return t.Format
	case "platform":
		return t.Platform
	case "chip":
		return t.Chip
	case "group":
		return t.Group
	case "year":
		return t.Year
	}
	return ""
}
func validGroup(k string) bool {
	switch k {
	case "author", "format", "platform", "chip", "group", "year", "license":
		return true
	}
	return false
}

type libraryQuery struct {
	Query      string    `json:"query"`
	Source     string    `json:"source"`
	Folder     string    `json:"folder"`
	Recursive  bool      `json:"recursive"`
	Format     string    `json:"format"`
	License    string    `json:"license"`
	GroupField string    `json:"groupField"`
	GroupKey   *string   `json:"groupKey"`
	IDs        *[]string `json:"ids"`
}

func (a *App) queryLibrary(w http.ResponseWriter, r *http.Request) {
	var q libraryQuery
	if !readQuery(w, r, &q, 4<<20) {
		return
	}
	if q.License != "" && !validLicense(q.License) {
		fail(w, 400, "Неизвестная лицензия")
		return
	}
	if len(q.Query) > 4096 || len(q.Folder) > 4096 || q.GroupKey != nil && !validGroup(q.GroupField) || q.IDs != nil && len(*q.IDs) > 100000 {
		fail(w, 400, "Некорректные фильтры")
		return
	}
	ids := map[string]bool{}
	if q.IDs != nil {
		for _, id := range *q.IDs {
			ids[id] = true
		}
	}
	ts := []Track{}
	a.mu.RLock()
	for _, t := range a.tracks {
		if q.IDs != nil && !ids[t.ID] || q.Source != "" && q.Source != "all" && t.Source != q.Source || q.Format != "" && q.Format != "all" && t.Format != q.Format {
			continue
		}
		parent := trackParent(t)
		if q.Recursive {
			if q.Folder != "" && parent != q.Folder && !strings.HasPrefix(parent, q.Folder+"/") {
				continue
			}
		} else if parent != q.Folder {
			continue
		}
		ts = append(ts, t)
	}
	a.mu.RUnlock()
	ts, ok := a.filterRequestRights(w, r, ts)
	if !ok {
		return
	}
	if e := a.applyMetadata(ts); e != nil {
		fail(w, 500, "Ошибка метаданных")
		return
	}
	query := queryNorm(q.Query)
	out := ts[:0]
	for _, t := range ts {
		if q.License != "" && t.License != q.License {
			continue
		}
		if q.GroupKey != nil && queryNorm(trackField(t, q.GroupField)) != *q.GroupKey {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(strings.Join([]string{t.Name, t.Path, t.Title, t.Author, t.Group, t.Year, t.Platform, t.Chip}, " ")), query) {
			continue
		}
		out = append(out, t)
	}
	sortTracks(out)
	compressedJSON(w, r, out)
}

type folderSummary struct {
	Path   string         `json:"path"`
	Name   string         `json:"name"`
	Parent string         `json:"parent"`
	Counts map[string]int `json:"counts"`
	Direct map[string]int `json:"direct"`
}

func (a *App) libraryTree(w http.ResponseWriter, r *http.Request) {
	nodes := map[string]*folderSummary{}
	node := func(path, name, parent string) *folderSummary {
		if n := nodes[path]; n != nil {
			return n
		}
		n := &folderSummary{path, name, parent, map[string]int{"all": 0}, map[string]int{"all": 0}}
		nodes[path] = n
		return n
	}
	root := node("", "Корень", "")
	fmts := map[string]bool{}
	ts, ok := a.filterRequestRights(w, r, a.trackSnapshot())
	if !ok {
		return
	}
	for _, t := range ts {
		fmts[t.Format] = true
		root.Counts["all"]++
		root.Counts[t.Source]++
		leaf := root
		parent := ""
		parts := strings.Split(t.Path, "/")
		for _, name := range parts[:len(parts)-1] {
			p := name
			if parent != "" {
				p = parent + "/" + name
			}
			leaf = node(p, name, parent)
			leaf.Counts["all"]++
			leaf.Counts[t.Source]++
			parent = p
		}
		leaf.Direct["all"]++
		leaf.Direct[t.Source]++
	}
	out := make([]*folderSummary, 0, len(nodes)-1)
	for p, n := range nodes {
		if p != "" {
			out = append(out, n)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	fs := []string{}
	for f := range fmts {
		fs = append(fs, f)
	}
	sort.Strings(fs)
	respond(w, map[string]any{"root": root, "folders": out, "formats": fs})
}

type libraryGroup struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Count int    `json:"count"`
}

func (a *App) libraryGroups(w http.ResponseWriter, r *http.Request) {
	field := r.URL.Query().Get("field")
	if !validGroup(field) {
		fail(w, 400, "Неизвестная группа")
		return
	}
	ts, ok := a.filterRequestRights(w, r, a.trackSnapshot())
	if !ok {
		return
	}
	if e := a.applyMetadata(ts); e != nil {
		fail(w, 500, "Ошибка метаданных")
		return
	}
	sortTracks(ts)
	groups := map[string]*libraryGroup{}
	for _, t := range ts {
		v := strings.TrimSpace(trackField(t, field))
		key := queryNorm(v)
		g := groups[key]
		if g == nil {
			if v == "" {
				v = "Не указано"
			} else if field == "format" {
				v = strings.ToUpper(v)
			}
			g = &libraryGroup{key, v, 0}
			groups[key] = g
		}
		g.Count++
	}
	out := []*libraryGroup{}
	for _, g := range groups {
		out = append(out, g)
	}
	respond(w, out)
}
func stationTag(t Track, k string) string {
	f := formatInfo(t.Format)
	v := strings.TrimSpace(trackField(t, k))
	if k == "chip" {
		if v == "" || v == "AY/YM" && f.Chip == "TurboSound" {
			return f.Chip
		}
	} else if v == "" {
		return f.Platform
	}
	return v
}
func stationStaticMatch(t Track, s Station) bool {
	if len(s.Formats) > 0 {
		ok := false
		for _, f := range s.Formats {
			if t.Format == f {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	if s.Family != "" && formatInfo(t.Format).Family != s.Family {
		return false
	}
	if s.Folder != "" && !strings.HasPrefix(t.Path, s.Folder+"/") {
		return false
	}
	return true
}
func stationMatches(t Track, s Station) bool {
	if s.License != "" && s.License != t.License {
		return false
	}
	if !stationStaticMatch(t, s) {
		return false
	}

	for _, f := range []string{"author", "platform", "chip", "group", "year"} {
		var filter string
		switch f {
		case "author":
			filter = s.Author
		case "platform":
			filter = s.Platform
		case "chip":
			filter = s.Chip
		case "group":
			filter = s.Group
		case "year":
			filter = s.Year
		}
		if filter == "" {
			continue
		}
		v := trackField(t, f)
		if f == "platform" || f == "chip" {
			v = stationTag(t, f)
		}
		if queryNorm(v) != queryNorm(filter) {
			return false
		}
	}
	return s.Query == "" || strings.Contains(strings.ToLower(strings.Join([]string{t.Name, t.Path, t.Title, t.Author, t.Group, t.Platform, t.Chip, t.Year}, " ")), queryNorm(s.Query))
}
func (a *App) publishedStation(w http.ResponseWriter, r *http.Request) (Station, bool) {
	var raw string
	var s Station
	if e := a.db.QueryRowContext(r.Context(), "SELECT config FROM stations WHERE id=? AND public=1", r.PathValue("id")).Scan(&raw); e != nil {
		fail(w, 404, "Радиостанция не опубликована")
		return s, false
	}
	if json.Unmarshal([]byte(raw), &s) != nil {
		fail(w, 500, "Ошибка радиостанции")
		return s, false
	}
	return s, true
}
func (a *App) stationTracks(w http.ResponseWriter, r *http.Request) {
	s, ok := a.publishedStation(w, r)
	if !ok {
		return
	}
	role := a.rightsRole(r)
	ts, e := a.selectStationRole(s, role)
	if e != nil {
		fail(w, 500, "Ошибка метаданных")
		return
	}
	sortTracks(ts)
	compressedJSON(w, r, ts)
}

// Same bounded recommendation algorithm as the client, without transferring
// the complete music collection. Preferences stay in the listener's browser
// and are sent only for this request, not persisted on the server.
func (a *App) personalRadio(w http.ResponseWriter, r *http.Request) {
	var p struct {
		Likes, Dislikes, Recent []string
		Weights                 map[string]float64
	}
	if !readQuery(w, r, &p, 2<<20) {
		return
	}
	if len(p.Likes) > 1000 || len(p.Dislikes) > 1000 || len(p.Recent) > 1000 || len(p.Weights) > 2000 {
		fail(w, 400, "Слишком много предпочтений")
		return
	}
	likes, dislikes, recent, short := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, id := range p.Likes {
		likes[id] = true
	}
	for _, id := range p.Dislikes {
		dislikes[id] = true
	}
	for i, id := range p.Recent {
		recent[id] = true
		if i < 12 {
			short[id] = true
		}
	}
	type rankedTrack struct {
		t     Track
		score float64
	}
	ts, ok := a.filterRequestRights(w, r, a.trackSnapshot())
	if !ok {
		return
	}
	ranked := []rankedTrack{}
	unseen := []Track{}
	for _, t := range ts {
		if dislikes[t.ID] {
			continue
		}
		score := p.Weights["mode:"+t.Mode] + p.Weights["format:"+t.Format] + p.Weights["folder:"+t.Source+":"+trackParent(t)] + rand.Float64()*5
		if likes[t.ID] {
			score += 5
		}
		if short[t.ID] {
			score -= 5
		}
		ranked = append(ranked, rankedTrack{t, score})
		if !recent[t.ID] {
			unseen = append(unseen, t)
		}
	}
	sort.Slice(ranked, func(i, j int) bool { return ranked[i].score > ranked[j].score })
	out := []Track{}
	chosen := map[string]bool{}
	pos := 0
	for len(out) < 50 && len(out) < len(ranked) {
		var t Track
		if len(out)%5 == 4 {
			for len(unseen) > 0 {
				i := rand.Intn(len(unseen))
				v := unseen[i]
				unseen[i] = unseen[len(unseen)-1]
				unseen = unseen[:len(unseen)-1]
				if !chosen[v.ID] {
					t = v
					break
				}
			}
		}
		if t.ID == "" {
			for pos < len(ranked) && chosen[ranked[pos].t.ID] {
				pos++
			}
			if pos >= len(ranked) {
				break
			}
			t = ranked[pos].t
			pos++
		}
		out = append(out, t)
		chosen[t.ID] = true
	}
	if e := a.applyMetadata(out); e != nil {
		fail(w, 500, "Ошибка метаданных")
		return
	}
	respond(w, out)
}

// Resolve only the entries explicitly chosen by the administrator, including
// descendants of selected directories. A path is matched on a component
// boundary, so e.g. ZX/Pack never includes ZX/Pack2.
type libraryPath struct {
	Source    string `json:"source"`
	Path      string `json:"path"`
	Directory bool   `json:"directory"`
}

func (a *App) libraryPaths(w http.ResponseWriter, r *http.Request) {
	var paths []libraryPath
	if !readQuery(w, r, &paths, 4<<20) {
		return
	}
	if len(paths) > 10000 {
		fail(w, 400, "Слишком много путей")
		return
	}
	files, dirs := map[string]bool{}, map[string]bool{}
	for _, p := range paths {
		if (p.Source != "music" && p.Source != "uploads") || p.Path == "" || len(p.Path) > 4096 {
			fail(w, 400, "Некорректный путь")
			return
		}
		key := p.Source + "\x00" + p.Path
		if p.Directory {
			dirs[key] = true
		} else {
			files[key] = true
		}
	}
	ts := []Track{}
	a.mu.RLock()
	for _, t := range a.tracks {
		prefix := t.Source + "\x00"
		matched := files[prefix+t.Path]
		if !matched {
			for p := trackParent(t); p != ""; {
				if dirs[prefix+p] {
					matched = true
					break
				}
				i := strings.LastIndex(p, "/")
				if i < 0 {
					break
				}
				p = p[:i]
			}
		}
		if matched || dirs[prefix+"."] {
			ts = append(ts, t)
		}
	}
	a.mu.RUnlock()
	ts, e := a.filterRights(ts, true)
	if e != nil {
		fail(w, 500, "Ошибка политики публикации")
		return
	}
	if e := a.applyMetadata(ts); e != nil {
		fail(w, 500, "Ошибка метаданных")
		return
	}
	sortTracks(ts)
	respond(w, ts)
}
func (a *App) selectStation(s Station) ([]Track, error) {
	role := "guest"
	if !s.Public {
		role = "admin"
	}
	return a.selectStationRole(s, role)
}
func (a *App) selectStationRole(s Station, role string) ([]Track, error) {
	ts, e := a.filterRightsRole(a.trackSnapshot(), role)
	if e != nil {
		return nil, e
	}
	out := ts[:0]
	for _, t := range ts {
		if stationStaticMatch(t, s) {
			out = append(out, t)
		}
	}
	if e := a.applyMetadata(out); e != nil {
		return nil, e
	}
	ts = out
	out = ts[:0]
	for _, t := range ts {
		if stationMatches(t, s) {
			out = append(out, t)
		}
	}
	return out, nil
}
func (a *App) stationPreview(w http.ResponseWriter, r *http.Request) {
	var s Station
	if !readQuery(w, r, &s, 16384) {
		return
	}
	// Name is not part of selection rules, so an unfinished editor is valid.
	s.Name = "Preview"
	if !stationValid(&s) {
		fail(w, 400, "Некорректные правила")
		return
	}
	// The admin editor can explicitly request its own playback selection.
	// Keep the default public preview for existing callers.
	var ts []Track
	var e error
	adminPreview := r.URL.Query().Get("audience") == "admin" && a.isRightsAdmin(r)
	if adminPreview {
		ts, e = a.selectStationRole(s, "admin")
	} else {
		ts, e = a.selectStation(s)
	}
	if e != nil {
		fail(w, 500, "Ошибка метаданных")
		return
	}
	if r.URL.Query().Get("tracks") == "1" {
		sortTracks(ts)
		respond(w, ts)
	} else {
		counts := map[string]int{"count": len(ts)}
		if adminPreview {
			counts["guestCount"] = 0
			counts["listenerCount"] = 0
			if s.Public {
				for _, t := range ts {
					if !a.rightsEnabled || t.PublicAllowed {
						counts["guestCount"]++
					}
					if !a.rightsEnabled || t.ListenerAllowed {
						counts["listenerCount"]++
					}
				}
			}
		}
		respond(w, counts)
	}
}
func (a *App) stationCounts(w http.ResponseWriter, r *http.Request) {
	rows, e := a.db.Query("SELECT config FROM stations")
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	stations := []Station{}
	for rows.Next() {
		var raw string
		var s Station
		if rows.Scan(&raw) != nil || json.Unmarshal([]byte(raw), &s) != nil {
			rows.Close()
			fail(w, 500, "Ошибка БД")
			return
		}
		stations = append(stations, s)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	ts, e := a.filterRights(a.trackSnapshot(), true)
	if e != nil {
		fail(w, 500, "Ошибка политики публикации")
		return
	}
	if e = a.applyMetadata(ts); e != nil {
		fail(w, 500, "Ошибка метаданных")
		return
	}
	counts := map[string]int{}
	own := r.URL.Query().Get("audience") == "admin" && a.isRightsAdmin(r)
	for _, s := range stations {
		n := 0
		for _, t := range ts {
			if (own || !a.rightsEnabled || !s.Public || t.PublicAllowed) && stationMatches(t, s) {
				n++
			}
		}
		counts[s.ID] = n
	}
	respond(w, counts)
}

type stationGroupCount struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

func (a *App) stationGroups(w http.ResponseWriter, r *http.Request) {
	field := r.URL.Query().Get("field")
	switch field {
	case "platform", "format", "chip", "family":
	default:
		fail(w, 400, "Неизвестная группа")
		return
	}
	ts := a.trackSnapshot()
	if e := a.applyMetadata(ts); e != nil {
		fail(w, 500, "Ошибка метаданных")
		return
	}
	sortTracks(ts)
	groups := map[string]*stationGroupCount{}
	for _, t := range ts {
		v := t.Format
		switch field {
		case "family":
			v = formatInfo(t.Format).Family
		case "platform", "chip":
			v = stationTag(t, field)
		}
		key := queryNorm(v)
		if key == "" {
			continue
		}
		g := groups[key]
		if g == nil {
			g = &stationGroupCount{Value: v}
			groups[key] = g
		}
		g.Count++
	}
	out := []*stationGroupCount{}
	for _, g := range groups {
		out = append(out, g)
	}
	respond(w, out)
}
