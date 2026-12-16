package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const zxOrigin = "https://zxart.ee"

var errZXMissing = errors.New("Оригинал недоступен")
var errZXTooLarge = errors.New("ZX-Art: превышен размер ответа")

type zxRecord struct {
	ID            int64           `json:"id"`
	Title         string          `json:"title"`
	InternalTitle string          `json:"internalTitle"`
	URL           string          `json:"url"`
	OriginalURL   json.RawMessage `json:"originalUrl"`
	Filename      string          `json:"originalFileName"`
	Type          string          `json:"type"`
	Year          json.RawMessage `json:"year"`
	AuthorIDs     []int64         `json:"authorIds"`
	Author        string          `json:"author,omitempty"`
	DateModified  int64           `json:"dateModified"`
}
type zxAuthor struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
}
type zxPage struct {
	Total  int    `json:"totalAmount"`
	Start  int    `json:"start"`
	Status string `json:"responseStatus"`
	Data   struct {
		Music   []zxRecord `json:"zxMusic"`
		Authors []zxAuthor `json:"author"`
	} `json:"responseData"`
}
type zxClient struct {
	client *http.Client
	origin string
	delay  time.Duration
	last   time.Time
}

// Allow only same-origin HTTPS redirects for the metadata client.
func zxRedirect(r *http.Request, via []*http.Request) error {
	if len(via) == 0 || len(via) > 4 || r.Method != "GET" || r.URL.Scheme != "https" || r.URL.User != nil || r.URL.Port() != "" || r.URL.Hostname() != "zxart.ee" {
		return http.ErrUseLastResponse
	}
	first := via[0]
	if first.Header.Get("Authorization") != "" || first.URL.Scheme != "https" || first.URL.User != nil || first.URL.Port() != "" || first.URL.Hostname() != "zxart.ee" {
		return http.ErrUseLastResponse
	}
	return nil
}
func newZXClient() *zxClient {
	c := &http.Client{Timeout: 30 * time.Second}
	c.CheckRedirect = zxRedirect
	return &zxClient{client: c, origin: zxOrigin, delay: time.Second}
}
func (c *zxClient) fetch(ctx context.Context, u string, limit int64) ([]byte, error) {
	if d := time.Until(c.last.Add(c.delay)); d > 0 {
		timer := time.NewTimer(d)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
	c.last = time.Now()
	req, e := http.NewRequestWithContext(ctx, "GET", u, nil)
	if e != nil {
		return nil, e
	}
	req.Header.Set("User-Agent", "RuneAmp/0.14 (+https://github.com/mirivlad/RuneAmp)")
	resp, e := c.client.Do(req)
	if e != nil {
		return nil, e
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 || resp.StatusCode == 410 {
		return nil, errZXMissing
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("ZX-Art HTTP %d", resp.StatusCode)
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if e != nil {
		return nil, e
	}
	if int64(len(b)) > limit {
		return nil, errZXTooLarge
	}
	return b, nil
}
func (c *zxClient) page(ctx context.Context, kind string, start int) (zxPage, error) {
	suffix := ""
	if kind == "author" {
		suffix = "/preset:apiShort"
	}
	u := fmt.Sprintf("%s/api/action:filter/export:%s/language:eng/start:%d/limit:200%s/filter:%sAll/", c.origin, kind, start, suffix, kind)
	var p zxPage
	b, e := c.fetch(ctx, u, 8<<20)
	if e != nil {
		return p, e
	}
	if e = json.Unmarshal(b, &p); e != nil {
		return p, e
	}
	if p.Status != "success" || p.Start != start || p.Total < 0 || p.Total > 200000 {
		return p, errors.New("Некорректная страница ZX-Art")
	}
	return p, nil
}
func zxText(s string) string {
	s = strings.TrimSpace(html.UnescapeString(s))
	if len(s) > 512 || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return ""
	}
	return s
}
func zxNorm(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, zxText(s))
}
func zxName(s string) string {
	if x, e := url.PathUnescape(s); e == nil {
		s = x
	}
	return zxNorm(strings.TrimSuffix(path.Base(s), path.Ext(s)))
}
func zxFormat(r zxRecord) string { return strings.ToLower(strings.TrimSpace(r.Type)) }
func zxPair(a, b string) string {
	a, b = zxNorm(a), zxNorm(b)
	if a == "" || b == "" {
		return ""
	}
	return a + b
}
func zxKey(f, s string) string {
	if s == "" {
		return ""
	}
	return f + ":" + s
}

type zxIndex struct {
	by      map[string][]int
	records []zxRecord
}

func newZXIndex(rs []zxRecord) *zxIndex {
	x := &zxIndex{by: map[string][]int{}, records: rs}
	for i, r := range rs {
		f := zxFormat(r)
		if formats[f] == "" {
			continue
		}
		keys := map[string]bool{}
		for _, s := range []string{zxName(r.Filename), zxNorm(r.Title), zxNorm(r.InternalTitle), zxPair(r.Title, r.Author), zxPair(r.Author, r.Title)} {
			k := zxKey(f, s)
			if k != "" && !keys[k] {
				x.by[k] = append(x.by[k], i)
				keys[k] = true
			}
		}
	}
	return x
}
func (x *zxIndex) candidates(t Track) []zxRecord {
	seen := map[int]bool{}
	var out []zxRecord
	for _, s := range []string{zxName(t.Name), zxNorm(t.Title), zxPair(t.Title, t.Author), zxPair(t.Author, t.Title)} {
		if s == "" {
			continue
		}
		for _, i := range x.by[zxKey(t.Format, s)] {
			if !seen[i] {
				seen[i] = true
				out = append(out, x.records[i])
			}
		}
	}
	// Limit automatic original checks; very common titles are not useful
	// identifiers. Exact filename or title+author candidates come first.
	score := func(r zxRecord) int {
		n := 0
		if zxName(t.Name) != "" && zxName(t.Name) == zxName(r.Filename) {
			n += 4
		}
		if zxNorm(t.Author) != "" && zxNorm(t.Author) == zxNorm(r.Author) {
			n += 3
		}
		if zxNorm(t.Title) != "" && zxNorm(t.Title) == zxNorm(r.Title) {
			n += 2
		}
		return n
	}
	sort.SliceStable(out, func(i, j int) bool { return score(out[i]) > score(out[j]) })
	return out
}
func zxURL(raw string, original bool) bool {
	u, e := url.Parse(raw)
	return e == nil && u.Scheme == "https" && u.Host == "zxart.ee" && u.User == nil && (!original || strings.HasPrefix(u.Path, "/file/id:"))
}
func (c *zxClient) hash(ctx context.Context, r zxRecord) (string, error) {
	var raw string
	if json.Unmarshal(r.OriginalURL, &raw) != nil || !zxURL(raw, true) {
		return "", errors.New("Нет безопасной ссылки на оригинал")
	}
	u := c.origin + strings.TrimPrefix(raw, zxOrigin)
	b, e := c.fetch(ctx, u, 2<<20)
	if e != nil {
		return "", e
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]), nil
}

type zxStatus struct {
	State        string `json:"state"`
	Phase        string `json:"phase"`
	Mode         string `json:"mode"`
	Verify       bool   `json:"verify"`
	AuthorOffset int    `json:"authorOffset"`
	MusicOffset  int    `json:"musicOffset"`
	CatalogTotal int    `json:"catalogTotal"`
	AuthorTotal  int    `json:"authorTotal"`
	Total        int    `json:"total"`
	Checked      int    `json:"checked"`
	Matched      int    `json:"matched"`
	Proposed     int    `json:"proposed"`
	Approved     int    `json:"approved"`
	Tagged       int    `json:"tagged"`
	Pending      int    `json:"pending"`
	ReviewTagged int    `json:"reviewTagged"`
	ReviewBulk   int    `json:"reviewBulk"`
	ReviewManual int    `json:"reviewManual"`
	NotFound     int    `json:"notFound"`
	Skipped      int    `json:"skipped"`
	Errors       int    `json:"errors"`
	Error        string `json:"error,omitempty"`
}
type zxMatch struct {
	TrackID string     `json:"trackID"`
	Name    string     `json:"name"`
	SHA     string     `json:"sha256"`
	Records []zxRecord `json:"records"`
	State   string     `json:"state"`
	Method  string     `json:"method,omitempty"`
}

func (a *App) initZX() error {
	_, e := a.db.Exec(`
 CREATE TABLE IF NOT EXISTS zxart_job (id INTEGER PRIMARY KEY CHECK(id=1), state TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS zxart_authors(id INTEGER PRIMARY KEY,title TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS zxart_catalog(id INTEGER PRIMARY KEY,record TEXT NOT NULL,hash TEXT NOT NULL DEFAULT '');
 CREATE INDEX IF NOT EXISTS zxart_catalog_hash ON zxart_catalog(hash);
 CREATE TABLE IF NOT EXISTS zxart_cache(id INTEGER PRIMARY KEY CHECK(id=1),updated INTEGER NOT NULL);
 CREATE TABLE IF NOT EXISTS zxart_seen(id INTEGER PRIMARY KEY);
 CREATE TABLE IF NOT EXISTS zxart_queue(id TEXT PRIMARY KEY,done INTEGER NOT NULL DEFAULT 0);
 CREATE TABLE IF NOT EXISTS zxart_matches(id TEXT PRIMARY KEY,record TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS zxart_metadata(id TEXT NOT NULL,field TEXT NOT NULL,value TEXT NOT NULL,source_id INTEGER NOT NULL,url TEXT NOT NULL,sha TEXT NOT NULL,updated INTEGER NOT NULL,method TEXT NOT NULL,PRIMARY KEY(id,field));
 `)
	if e != nil {
		return e
	}
	s, e := a.zxState()
	if e != nil {
		return e
	}
	if s.State == "running" {
		s.State = "paused"
		s.Error = "Сервер перезапущен; можно продолжить"
		return a.zxSave(s)
	}
	return nil
}
func (a *App) zxState() (zxStatus, error) {
	var s zxStatus
	var raw string
	e := a.db.QueryRow("SELECT state FROM zxart_job WHERE id=1").Scan(&raw)
	if errors.Is(e, sql.ErrNoRows) {
		s.State = "idle"
		return s, nil
	}
	if e != nil {
		return s, e
	}
	e = json.Unmarshal([]byte(raw), &s)
	return s, e
}
func zxSaveTx(tx *sql.Tx, s zxStatus) error {
	b, _ := json.Marshal(s)
	_, e := tx.Exec("INSERT INTO zxart_job(id,state) VALUES(1,?) ON CONFLICT(id) DO UPDATE SET state=excluded.state", string(b))
	return e
}
func (a *App) zxSave(s zxStatus) error {
	tx, e := a.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = zxSaveTx(tx, s); e != nil {
		return e
	}
	return tx.Commit()
}
func (a *App) zxStatus(w http.ResponseWriter, r *http.Request) {
	s, e := a.zxState()
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	if e = a.db.QueryRow(`SELECT
 COALESCE(SUM(CASE WHEN json_extract(record,'$.state')='proposed' THEN 1 ELSE 0 END),0),
 COALESCE(SUM(CASE WHEN json_extract(record,'$.state')='approved' AND json_extract(record,'$.method')='tags' THEN 1 ELSE 0 END),0),
 COALESCE(SUM(CASE WHEN json_extract(record,'$.state')='approved' AND json_extract(record,'$.method')='bulk' THEN 1 ELSE 0 END),0),
 COALESCE(SUM(CASE WHEN json_extract(record,'$.state')='approved' AND COALESCE(json_extract(record,'$.method'),'manual')='manual' THEN 1 ELSE 0 END),0)
 FROM zxart_matches`).Scan(&s.Pending, &s.ReviewTagged, &s.ReviewBulk, &s.ReviewManual); e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	respond(w, s)
}
func (a *App) zxControl(w http.ResponseWriter, r *http.Request) {
	a.zxMu.Lock()
	defer a.zxMu.Unlock()
	var p struct {
		Action  string   `json:"action"`
		Mode    string   `json:"mode"`
		Verify  bool     `json:"verify"`
		Refresh bool     `json:"refresh"`
		IDs     []string `json:"ids"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(&p) != nil || d.Decode(new(any)) != io.EOF || len(p.IDs) > 100000 {
		fail(w, 400, "Некорректный запрос")
		return
	}
	s, e := a.zxState()
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	switch p.Action {
	case "pause", "cancel":
		if a.zxCancel != nil {
			a.zxStop = p.Action
			a.zxCancel()
			respond(w, s)
			return
		}
		if p.Action == "cancel" && (s.State == "paused" || s.State == "failed") {
			s.State = "cancelled"
			if e = a.zxSave(s); e != nil {
				fail(w, 500, "Ошибка БД")
				return
			}
		}
		respond(w, s)
		return
	case "resume":
		if a.zxCancel != nil || s.State != "paused" && s.State != "failed" {
			fail(w, 409, "Нет приостановленной задачи")
			return
		}
	case "start":
		if a.zxCancel != nil || s.State == "running" {
			fail(w, 409, "Задача уже выполняется")
			return
		}
		if p.Mode != "fill" && p.Mode != "update" && p.Mode != "force" {
			fail(w, 400, "Неизвестный режим")
			return
		}
		a.mu.RLock()
		ids := make([]string, 0, len(a.tracks))
		if len(p.IDs) == 0 {
			for id := range a.tracks {
				ids = append(ids, id)
			}
		} else {
			for _, id := range p.IDs {
				if _, ok := a.tracks[id]; !ok {
					a.mu.RUnlock()
					fail(w, 404, "Трек не найден")
					return
				}
				ids = append(ids, id)
			}
		}
		a.mu.RUnlock()
		tx, e := a.db.Begin()
		if e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		defer tx.Rollback()
		var last int64
		e = tx.QueryRow("SELECT updated FROM zxart_cache WHERE id=1").Scan(&last)
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			fail(w, 500, "Ошибка БД")
			return
		}
		refresh := p.Refresh || last == 0 || time.Since(time.Unix(last, 0)) > 7*24*time.Hour
		queries := []string{"DELETE FROM zxart_queue"}
		if refresh {
			queries = append(queries, "DELETE FROM zxart_authors", "DELETE FROM zxart_seen", "DELETE FROM zxart_cache")
		}
		for _, q := range queries {
			if _, e = tx.Exec(q); e != nil {
				fail(w, 500, "Ошибка БД")
				return
			}
		}
		// Keep the original hashes cache and existing review results. Upsert
		// catalog rows; hashes are invalidated if the source record changes.
		s = zxStatus{State: "running", Phase: "authors", Mode: p.Mode, Verify: p.Verify}
		if !refresh {
			s.Phase = "matching"
		}
		for _, id := range ids {
			result, e := tx.Exec("INSERT OR IGNORE INTO zxart_queue(id) VALUES(?)", id)
			if e != nil {
				fail(w, 500, "Ошибка БД")
				return
			}
			n, _ := result.RowsAffected()
			s.Total += int(n)
		}
		if e = zxSaveTx(tx, s); e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		if e = tx.Commit(); e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
	default:
		fail(w, 400, "Неизвестное действие")
		return
	}
	s.State = "running"
	s.Error = ""
	if e = a.zxSave(s); e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.zxCancel = cancel
	a.zxStop = ""
	go a.runZX(ctx, s, newZXClient())
	respond(w, s)
}
func (a *App) runZX(ctx context.Context, s zxStatus, c *zxClient) {
	e := a.processZX(ctx, &s, c)
	a.zxMu.Lock()
	defer a.zxMu.Unlock()
	stopped := ctx.Err() != nil
	if a.zxCancel != nil {
		a.zxCancel()
	}
	a.zxCancel = nil
	if stopped {
		if a.zxStop == "cancel" {
			s.State = "cancelled"
		} else {
			s.State = "paused"
		}
	} else if e != nil {
		s.State = "failed"
		s.Error = e.Error()
	} else {
		s.State = "done"
	}
	if e = a.zxSave(s); e != nil {
		log.Printf("ZX-Art checkpoint: %v", e)
	}
}
func (a *App) processZX(ctx context.Context, s *zxStatus, c *zxClient) error {
	for s.Phase == "authors" || s.Phase == "catalog" {
		kind, start := "author", s.AuthorOffset
		if s.Phase == "catalog" {
			kind = "zxMusic"
			start = s.MusicOffset
		}
		p, e := c.page(ctx, kind, start)
		if e != nil {
			return e
		}
		n := len(p.Data.Authors)
		if kind == "zxMusic" {
			n = len(p.Data.Music)
		}
		if n == 0 && start < p.Total {
			return errors.New("ZX-Art: пустая страница до конца каталога")
		}
		tx, e := a.db.BeginTx(ctx, nil)
		if e != nil {
			return e
		}
		err := func() error {
			defer tx.Rollback()
			if kind == "author" {
				for _, v := range p.Data.Authors {
					if _, e = tx.Exec("INSERT OR REPLACE INTO zxart_authors VALUES(?,?)", v.ID, zxText(v.Title)); e != nil {
						return e
					}
				}
				s.AuthorTotal = p.Total
				s.AuthorOffset += n
				if s.AuthorOffset >= p.Total {
					s.Phase = "catalog"
				}
			} else {
				for _, v := range p.Data.Music {
					if v.ID <= 0 || !zxURL(v.URL, false) {
						continue
					}
					if _, e = tx.Exec("INSERT OR IGNORE INTO zxart_seen VALUES(?)", v.ID); e != nil {
						return e
					}
					b, _ := json.Marshal(v)
					if _, e = tx.Exec("INSERT INTO zxart_catalog(id,record) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET hash=CASE WHEN record=excluded.record THEN hash ELSE '' END,record=excluded.record", v.ID, string(b)); e != nil {
						return e
					}
				}
				s.MusicOffset += n
				s.CatalogTotal = p.Total
				if s.MusicOffset >= p.Total {
					if _, e = tx.Exec("DELETE FROM zxart_catalog WHERE id NOT IN (SELECT id FROM zxart_seen)"); e != nil {
						return e
					}
					if _, e = tx.Exec("INSERT OR REPLACE INTO zxart_cache VALUES(1,?)", time.Now().Unix()); e != nil {
						return e
					}
					s.Phase = "matching"
				}
			}
			if e = zxSaveTx(tx, *s); e != nil {
				return e
			}
			return tx.Commit()
		}()
		if err != nil { // Reload committed checkpoint after an interrupted transaction.
			old, e := a.zxState()
			if e == nil {
				*s = old
			}
			return err
		}
	}
	authors := map[int64]string{}
	rows, e := a.db.Query("SELECT id,title FROM zxart_authors")
	if e != nil {
		return e
	}
	for rows.Next() {
		var id int64
		var name string
		if e = rows.Scan(&id, &name); e != nil {
			rows.Close()
			return e
		}
		authors[id] = name
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	rows, e = a.db.Query("SELECT record,hash FROM zxart_catalog")
	if e != nil {
		return e
	}
	rs := []zxRecord{}
	hashes := map[int64]string{}
	for rows.Next() {
		var raw, h string
		var r zxRecord
		if e = rows.Scan(&raw, &h); e != nil {
			rows.Close()
			return e
		}
		if json.Unmarshal([]byte(raw), &r) != nil {
			continue
		}
		names := []string{}
		for _, id := range r.AuthorIDs {
			if n := authors[id]; n != "" {
				names = append(names, n)
			}
		}
		if len(names) == len(r.AuthorIDs) {
			r.Author = strings.Join(names, ", ")
		}
		rs = append(rs, r)
		if h != "" {
			hashes[r.ID] = h
		}
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	idx := newZXIndex(rs)
	knownFormats := map[string]bool{}
	byID := map[int64]zxRecord{}
	approved := map[string]zxMatch{}
	byHash := map[string][]zxRecord{}
	for _, r := range rs {
		byID[r.ID] = r
		f := zxFormat(r)
		if formats[f] != "" {
			knownFormats[f] = true
			if h := hashes[r.ID]; h != "" {
				k := zxKey(f, h)
				byHash[k] = append(byHash[k], r)
			}
		}
	}
	hashedFormats := map[string]bool{}
	unavailable := map[int64]bool{}
	for k := range byHash {
		hashedFormats[strings.SplitN(k, ":", 2)[0]] = true
	}
	rows, e = a.db.Query("SELECT record FROM zxart_matches WHERE json_extract(record,'$.state')='approved'")
	if e != nil {
		return e
	}
	for rows.Next() {
		var raw string
		var m zxMatch
		if e = rows.Scan(&raw); e != nil {
			rows.Close()
			return e
		}
		if json.Unmarshal([]byte(raw), &m) == nil && len(m.Records) == 1 {
			approved[m.TrackID] = m
		}
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}

	rows, e = a.db.Query("SELECT id FROM zxart_queue WHERE done=0 ORDER BY id")
	if e != nil {
		return e
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if e = rows.Scan(&id); e != nil {
			rows.Close()
			return e
		}
		ids = append(ids, id)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	buf := make([]byte, 128<<10)
	type pendingMatch struct {
		t Track
		m zxMatch
	}
	pending := make([]pendingMatch, 0, 128)
	flush := func() error {
		if len(pending) == 0 {
			return nil
		}
		a.scanMu.Lock()
		defer a.scanMu.Unlock()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		for i := range pending {
			p := &pending[i]
			if p.m.State != "matched" && p.m.State != "approved" {
				continue
			}
			a.mu.RLock()
			current, exists := a.tracks[p.m.TrackID]
			a.mu.RUnlock()
			if !exists || current.Path != p.t.Path || current.Source != p.t.Source || current.Size != p.t.Size {
				p.m.State = "error"
				continue
			}
			h, e := a.hashDuplicate(ctx, p.t, buf)
			if e != nil || h != p.m.SHA {
				p.m.State = "error"
			}
		}
		tx, e := a.db.BeginTx(ctx, nil)
		if e != nil {
			return e
		}
		defer tx.Rollback()
		next := *s
		for _, p := range pending {
			m := p.m
			id := m.TrackID
			if m.State == "matched" || m.State == "approved" {
				method := "sha256"
				if m.State == "approved" {
					method = m.Method
					if method == "" {
						method = "manual"
					}
				}
				if e = zxApply(tx, p.t, m.Records[0], m.SHA, s.Mode, method); e != nil {
					return e
				}
			}
			if m.State == "matched" || m.State == "proposed" || m.State == "approved" {
				raw, _ := json.Marshal(m)
				if _, e = tx.Exec("INSERT OR REPLACE INTO zxart_matches VALUES(?,?)", id, string(raw)); e != nil {
					return e
				}
			} else {
				if _, e = tx.Exec("DELETE FROM zxart_matches WHERE id=?", id); e != nil {
					return e
				}
			}
			if _, e = tx.Exec("UPDATE zxart_queue SET done=1 WHERE id=?", id); e != nil {
				return e
			}
			next.Checked++
			switch m.State {
			case "matched":
				next.Matched++
			case "approved":
				if m.Method == "tags" {
					next.Tagged++
				} else {
					next.Approved++
				}
			case "proposed":
				next.Proposed++
			case "skipped":
				next.Skipped++
			case "error":
				next.Errors++
			default:
				next.NotFound++
			}
		}
		if e = zxSaveTx(tx, next); e != nil {
			return e
		}
		if e = tx.Commit(); e != nil {
			return e
		}
		*s = next
		pending = pending[:0]
		return nil
	}
	for _, id := range ids {
		if e = ctx.Err(); e != nil {
			return e
		}
		a.mu.RLock()
		t, ok := a.tracks[id]
		a.mu.RUnlock()
		candidates := idx.candidates(t)
		previous, hasApproval := approved[id]
		var saved zxRecord
		var hasSaved bool
		if hasApproval {
			saved, hasSaved = byID[previous.Records[0].ID]
		}
		m := zxMatch{TrackID: id, Name: t.Name, State: "not-found"}
		if !ok || t.Size > 2<<20 || !knownFormats[t.Format] {
			m.State = "skipped"
		} else if len(candidates) > 0 || s.Verify && hashedFormats[t.Format] || hasApproval {
			if len(candidates) > 8 {
				candidates = candidates[:8]
			}
			m.Records = candidates
			if len(candidates) > 0 {
				m.State = "proposed"
			}
			m.SHA, e = a.hashDuplicate(ctx, t, buf)
			if e != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				m.State = "error"
			} else if hasApproval && hasSaved && previous.SHA == m.SHA && zxFormat(saved) == t.Format {
				m.State = "approved"
				m.Method = previous.Method
				m.Records = []zxRecord{saved}
			} else if s.Verify {
				exact := append([]zxRecord(nil), byHash[zxKey(t.Format, m.SHA)]...)
				seenExact := map[int64]bool{}
				for _, r := range exact {
					seenExact[r.ID] = true
				}
				for _, r := range candidates {
					if unavailable[r.ID] {
						continue
					}
					var raw string
					if json.Unmarshal(r.OriginalURL, &raw) != nil || !zxURL(raw, true) {
						continue
					}
					h := hashes[r.ID]
					if h == "" {
						h, e = c.hash(ctx, r)
						if errors.Is(e, errZXMissing) || errors.Is(e, errZXTooLarge) {
							unavailable[r.ID] = true
							continue
						}
						if e != nil {
							if ctx.Err() != nil {
								return ctx.Err()
							}
							return e
						}
						if _, e = a.db.Exec("UPDATE zxart_catalog SET hash=? WHERE id=?", h, r.ID); e != nil {
							return e
						}
						hashes[r.ID] = h
						k := zxKey(t.Format, h)
						byHash[k] = append(byHash[k], r)
						hashedFormats[t.Format] = true
					}
					if h == m.SHA && !seenExact[r.ID] {
						seenExact[r.ID] = true
						exact = append(exact, r)
					}
				}
				if len(exact) == 1 {
					m.State = "matched"
					m.Records = exact
				} else if len(exact) > 1 {
					m.State = "proposed"
					m.Records = exact
				}
			}
		}
		if m.State == "proposed" {
			if level, source := zxConfidence(t, m.Records); level == "tags" {
				for _, candidate := range m.Records {
					if candidate.ID == source {
						m.State = "approved"
						m.Method = "tags"
						m.Records = []zxRecord{candidate}
						break
					}
				}
			}
		}
		pending = append(pending, pendingMatch{t, m})
		// Publish confirmed/candidate results promptly, batch empty results.
		if len(pending) >= 128 || m.State == "matched" || m.State == "proposed" || m.State == "approved" {
			if e = flush(); e != nil {
				return e
			}
		}
	}
	return flush()
}

func zxApply(tx *sql.Tx, t Track, r zxRecord, sha, mode, method string) error {
	if !zxURL(r.URL, false) || len(sha) != 64 {
		return errors.New("Некорректный источник")
	}
	year := strings.Trim(string(r.Year), "\"")
	if y, e := strconv.Atoi(year); e != nil || y < 1900 || y > 2100 {
		year = ""
	}
	values := map[string]string{"title": zxText(r.Title), "author": zxText(r.Author), "year": year}
	for field, value := range values {
		if value == "" {
			continue
		}
		var manual string
		err := tx.QueryRow("SELECT value FROM track_metadata WHERE id=? AND field=?", t.ID, field).Scan(&manual)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil && mode != "force" {
			continue
		}
		var old string
		err = tx.QueryRow("SELECT value FROM zxart_metadata WHERE id=? AND field=?", t.ID, field).Scan(&old)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if mode == "fill" && (err == nil || *metadataField(&t.Metadata, field) != "") {
			continue
		}
		if mode == "update" && errors.Is(err, sql.ErrNoRows) && *metadataField(&t.Metadata, field) != "" {
			continue
		}
		if mode == "force" {
			if _, e := tx.Exec("DELETE FROM track_metadata WHERE id=? AND field=?", t.ID, field); e != nil {
				return e
			}
		}
		if _, e := tx.Exec("INSERT INTO zxart_metadata VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(id,field) DO UPDATE SET value=excluded.value,source_id=excluded.source_id,url=excluded.url,sha=excluded.sha,updated=excluded.updated,method=excluded.method", t.ID, field, value, r.ID, r.URL, sha, time.Now().Unix(), method); e != nil {
			return e
		}
	}
	return nil
}
func (a *App) zxMatches(w http.ResponseWriter, r *http.Request) {
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if offset < 0 {
		offset = 0
	}
	var rows *sql.Rows
	var e error
	if raw := r.URL.Query().Get("ids"); raw != "" {
		ids := strings.Split(raw, ",")
		if len(ids) > 50 {
			fail(w, 400, "До 50 записей")
			return
		}
		args := make([]any, len(ids))
		for i, id := range ids {
			args[i] = id
		}
		rows, e = a.db.Query("SELECT record FROM zxart_matches WHERE json_extract(record,'$.state')='proposed' AND id IN ("+strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+") ORDER BY id", args...)
	} else {
		rows, e = a.db.Query("SELECT record FROM zxart_matches WHERE json_extract(record,'$.state')='proposed' ORDER BY id LIMIT 50 OFFSET ?", offset)
	}
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	defer rows.Close()
	out := []zxMatch{}
	for rows.Next() {
		var raw string
		var m zxMatch
		if rows.Scan(&raw) == nil && json.Unmarshal([]byte(raw), &m) == nil {
			out = append(out, m)
		}
	}
	if rows.Err() != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	respond(w, out)
}
func (a *App) zxApprove(w http.ResponseWriter, r *http.Request) {
	a.zxMu.Lock()
	defer a.zxMu.Unlock()
	if a.zxCancel != nil {
		fail(w, 409, "Приостановите задачу перед подтверждением")
		return
	}
	var p struct {
		ID       string `json:"id"`
		SourceID int64  `json:"sourceID"`
		Mode     string `json:"mode"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(&p) != nil || d.Decode(new(any)) != io.EOF || (p.Mode != "fill" && p.Mode != "update" && p.Mode != "force") {
		fail(w, 400, "Некорректный запрос")
		return
	}
	a.scanMu.Lock()
	defer a.scanMu.Unlock()
	a.mu.RLock()
	t, ok := a.tracks[p.ID]
	a.mu.RUnlock()
	if !ok {
		fail(w, 404, "Трек не найден")
		return
	}
	var raw string
	var m zxMatch
	if a.db.QueryRow("SELECT record FROM zxart_matches WHERE id=?", p.ID).Scan(&raw) != nil || json.Unmarshal([]byte(raw), &m) != nil || m.State != "proposed" {
		fail(w, 404, "Совпадение не найдено")
		return
	}
	h, e := a.hashDuplicate(r.Context(), t, make([]byte, 128<<10))
	if e != nil || h != m.SHA {
		fail(w, 409, "Файл изменился")
		return
	}
	for _, candidate := range m.Records {
		if candidate.ID == p.SourceID {
			tx, e := a.db.BeginTx(r.Context(), nil)
			if e != nil {
				fail(w, 500, "Ошибка БД")
				return
			}
			defer tx.Rollback()
			if e = zxApply(tx, t, candidate, h, p.Mode, "manual"); e != nil {
				fail(w, 500, e.Error())
				return
			}
			m.State = "approved"
			m.Method = "manual"
			m.Records = []zxRecord{candidate}
			b, _ := json.Marshal(m)
			if _, e = tx.Exec("UPDATE zxart_matches SET record=? WHERE id=?", string(b), p.ID); e != nil {
				fail(w, 500, "Ошибка БД")
				return
			}
			if e = tx.Commit(); e != nil {
				fail(w, 500, "Ошибка БД")
				return
			}
			respond(w, map[string]bool{"ok": true})
			return
		}
	}
	fail(w, 400, "Кандидат не найден")
}

func (a *App) pruneZXChanged(ts map[string]Track) error {
	rows, e := a.db.Query("SELECT DISTINCT id,sha FROM zxart_metadata")
	if e != nil {
		return e
	}
	type entry struct{ id, sha string }
	entries := []entry{}
	for rows.Next() {
		var v entry
		if e = rows.Scan(&v.id, &v.sha); e != nil {
			rows.Close()
			return e
		}
		entries = append(entries, v)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	buf := make([]byte, 128<<10)
	hashes := map[string]string{}
	changed := []entry{}
	for _, v := range entries {
		t, ok := ts[v.id]
		if !ok {
			continue
		}
		h, ok := hashes[v.id]
		if !ok {
			h, e = a.hashDuplicate(context.Background(), t, buf)
			if e != nil {
				continue
			}
			hashes[v.id] = h
		}
		if h != v.sha {
			changed = append(changed, v)
		}
	}
	if len(changed) == 0 {
		return nil
	}
	tx, e := a.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	for _, v := range changed {
		if _, e = tx.Exec("DELETE FROM zxart_metadata WHERE id=? AND sha=?", v.id, v.sha); e != nil {
			return e
		}
		if _, e = tx.Exec("DELETE FROM zxart_matches WHERE id=?", v.id); e != nil {
			return e
		}
	}
	return tx.Commit()
}
