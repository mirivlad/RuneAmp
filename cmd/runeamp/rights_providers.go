package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"
	"unicode"
)

type rightsLookup struct {
	Track    Track
	SHA, MD5 string
	Refs     []archiveHint
}
type rightsProvider struct {
	ID, Name                  string
	Enabled, Available, Local bool
	Lookup                    func(context.Context, rightsLookup) []archiveHint
}

func (a *App) initRightsProviders() error {
	_, e := a.db.Exec(`
 CREATE TABLE IF NOT EXISTS rights_provider_switches(provider TEXT PRIMARY KEY,enabled INTEGER NOT NULL);
 CREATE TABLE IF NOT EXISTS rights_provider_stats(provider TEXT PRIMARY KEY,lookups INTEGER NOT NULL DEFAULT 0,matches INTEGER NOT NULL DEFAULT 0,candidates INTEGER NOT NULL DEFAULT 0,errors INTEGER NOT NULL DEFAULT 0,last_attempt INTEGER NOT NULL DEFAULT 0,blocked_until INTEGER NOT NULL DEFAULT 0);
 CREATE TABLE IF NOT EXISTS rights_catalog_state(provider TEXT PRIMARY KEY,updated INTEGER NOT NULL,count INTEGER NOT NULL);
 CREATE TABLE IF NOT EXISTS rights_catalog_refresh(provider TEXT PRIMARY KEY,attempted INTEGER NOT NULL,error TEXT NOT NULL DEFAULT '');
 CREATE TABLE IF NOT EXISTS rights_catalog_active(provider TEXT PRIMARY KEY,storage TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS rights_catalog_versions(provider TEXT NOT NULL,storage TEXT PRIMARY KEY);

 CREATE TABLE IF NOT EXISTS rights_catalog(provider TEXT NOT NULL,record_key TEXT NOT NULL,sha TEXT NOT NULL DEFAULT '',md5 TEXT NOT NULL DEFAULT '',filename TEXT NOT NULL DEFAULT '',title TEXT NOT NULL DEFAULT '',author TEXT NOT NULL DEFAULT '',format TEXT NOT NULL DEFAULT '',archive_path TEXT NOT NULL DEFAULT '',source TEXT NOT NULL,license TEXT NOT NULL DEFAULT '',evidence TEXT NOT NULL DEFAULT '',display_author TEXT NOT NULL DEFAULT '',PRIMARY KEY(provider,record_key));
 CREATE INDEX IF NOT EXISTS rights_catalog_sha ON rights_catalog(provider,sha) WHERE sha<>'';
 CREATE INDEX IF NOT EXISTS rights_catalog_md5 ON rights_catalog(provider,md5) WHERE md5<>'';
 CREATE INDEX IF NOT EXISTS rights_catalog_filename ON rights_catalog(provider,filename) WHERE filename<>'';
 CREATE INDEX IF NOT EXISTS rights_catalog_title ON rights_catalog(provider,title,author) WHERE title<>'';
 CREATE INDEX IF NOT EXISTS rights_catalog_path ON rights_catalog(provider,archive_path) WHERE archive_path<>'';
 CREATE TABLE IF NOT EXISTS rights_author_grants(id INTEGER PRIMARY KEY AUTOINCREMENT,author TEXT NOT NULL,author_key TEXT NOT NULL,format TEXT NOT NULL,license TEXT NOT NULL,source TEXT NOT NULL,evidence TEXT NOT NULL,created INTEGER NOT NULL);
 CREATE INDEX IF NOT EXISTS rights_author_grants_key ON rights_author_grants(author_key,format);
 `)
	if e == nil {
		e = a.initAuthorSites()
		if e == nil {
			e = a.initTrustedRights()
		}
	}
	return e
}

var catalogProviders = []struct{ ID, Name string }{
	{"modland", "ModLand"}, {"hvsc", "HVSC / STIL"}, {"demozoo", "Demozoo"}, {"scene", "Scene.org"}, {"amp", "Amiga Music Preservation"}, {"csdb", "CSDb"}, {"sndh", "SNDH Archive"}, {"botb-index", "Battle of the Bits (каталог)"}, {"author-index", "Авторские сайты / релизы"},
}

func catalogProviderName(id string) string {
	for _, p := range catalogProviders {
		if p.ID == id {
			return p.Name
		}
	}
	return ""
}
func rightsKey(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
func validRightsURL(raw string) bool {
	if len(raw) > 2048 || strings.ContainsAny(raw, "\r\n\t") {
		return false
	}
	u, e := url.Parse(raw)
	return e == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Opaque == ""
}
func rightsDigest(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
func trimRightsText(s string, n int) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, s))
	rs := []rune(s)
	if len(rs) > n {
		return string(rs[:n])
	}
	return s
}
func rightProviderDisabled(id string) bool {
	for _, v := range strings.Split(os.Getenv("RUNEAMP_RIGHTS_DISABLED_PROVIDERS"), ",") {
		if strings.TrimSpace(v) == id {
			return true
		}
	}
	return false
}
func searxEndpoint() string {
	// This endpoint is an operator-controlled service, not a URL supplied
	// by a listener, catalog entry or search result. It may be a LAN service.
	raw := strings.TrimSpace(os.Getenv("RUNEAMP_SEARXNG_URL"))
	u, e := url.Parse(raw)
	if e != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	u.Path = strings.TrimRight(u.Path, "/")
	if !strings.HasSuffix(u.Path, "/search") {
		u.Path += "/search"
	}
	return u.String()
}
func rightsSearchTerms(t Track) (title, author, filename string) {
	clean := func(v string) string {
		return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) || r == '"' || r == '\\' || r == '/' {
				return ' '
			}
			return r
		}, trimRightsText(v, 160))), " ")
	}
	filename = clean(path.Base(t.Path))
	if filename == "." || filename == "" {
		filename = clean(t.Name)
	}
	title = clean(t.Title)
	if title == "" {
		title = strings.TrimSuffix(filename, path.Ext(filename))
	}
	author = clean(t.Author)
	return
}
func searxRightsLookup(ctx context.Context, c *http.Client, endpoint string, t Track) []archiveHint {
	status := func(s string) []archiveHint { return []archiveHint{{Provider: "SearXNG", Status: s}} }
	title, author, _ := rightsSearchTerms(t)
	if len([]rune(title)) < 3 {
		return status("not-found")
	}
	parts := []string{fmt.Sprintf("%q", title)}
	if author != "" {
		parts = append(parts, fmt.Sprintf("%q", author))
	}
	parts = append(parts, trimRightsText(t.Format, 16), "(license OR licence OR copyright OR permission OR freeware OR \"Creative Commons\")")
	u, e := url.Parse(endpoint)
	if e != nil {
		return status("error")
	}
	q := u.Query()
	q.Set("q", strings.Join(parts, " "))
	q.Set("format", "json")
	q.Set("safesearch", "0")
	u.RawQuery = q.Encode()
	b, e := archiveGet(ctx, c, u.String(), 2<<20)
	if e != nil {
		return []archiveHint{{Provider: "SearXNG", Status: "error", Text: e.Error()}}
	}
	var result struct {
		Results      []struct{ URL, Title, Content string } `json:"results"`
		Unresponsive []json.RawMessage                      `json:"unresponsive_engines"`
	}
	if json.Unmarshal(b, &result) != nil || result.Results == nil {
		return status("error")
	}
	out := []archiveHint{}
	seen := map[string]bool{}
	for _, v := range result.Results {
		if !validRightsURL(v.URL) || seen[v.URL] {
			continue
		}
		seen[v.URL] = true
		// Never follow arbitrary search-result URLs on the server. Snippets
		// cannot establish a grant, even when they mention a CC identifier.
		raw := trimRightsText(v.Title+" — "+v.Content, 1200)
		h := archiveHint{Provider: "SearXNG", Source: v.URL, Text: raw, Status: "search-hit"}
		if l := retroLicenseHint(raw); l != "" {
			h.License = l
			h.Status = "review"
		}
		out = append(out, h)
		if len(out) >= 5 {
			break
		}
	}
	if len(out) == 0 {
		if len(result.Unresponsive) > 0 {
			return status("error")
		}
		return status("not-found")
	}
	return out
}
func botbRightsLookup(ctx context.Context, c *http.Client, t Track) []archiveHint {
	status := func(s string) []archiveHint { return []archiveHint{{Provider: "Battle of the Bits", Status: s}} }
	title, author, filename := rightsSearchTerms(t)
	// The BotB path-based search rejects encoded question marks (HTTP 400)
	// and percent signs can trigger HTTP 500. Normalize only the query;
	// identity matching below still compares the original title and filename.
	query := strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if r == '?' || r == '%' || r == '#' {
			return ' '
		}
		return r
	}, title)), " ")
	if len([]rune(strings.ReplaceAll(query, " ", ""))) < 3 {
		return status("not-found")
	}
	raw, e := archiveGet(ctx, c, "https://battleofthebits.com/api/v1/entry/search/"+url.PathEscape(query)+"/0/10", 2<<20)
	if e != nil {
		var oversized archiveSizeError
		if errors.As(e, &oversized) {
			return []archiveHint{{Provider: "Battle of the Bits", Status: "query-error", Text: "Слишком широкий запрос; " + oversized.Error()}}
		}
		var status archiveHTTPError
		if errors.As(e, &status) && status.Code == 400 {
			return []archiveHint{{Provider: "Battle of the Bits", Status: "query-error", Text: "Архив отклонил запрос (HTTP 400); причина не подтверждена"}}
		}
		return []archiveHint{{Provider: "Battle of the Bits", Status: "error", Text: e.Error()}}
	}
	var entries []struct {
		ID     string `json:"id"`
		Title  string `json:"title"`
		Format string `json:"format_token"`
		Author string `json:"authors_display"`
		URL    string `json:"profile_url"`
		Date   string `json:"datetime"`
	}
	if json.Unmarshal(raw, &entries) != nil {
		return status("error")
	}
	out := []archiveHint{}
	for _, v := range entries {
		// Metadata is an identity lead, never sufficient for automatic rights.
		if rightsKey(v.Title) != rightsKey(title) && rightsKey(v.Title) != rightsKey(filename) {
			continue
		}
		if !strings.EqualFold(v.Format, t.Format) {
			continue
		}
		if author != "" && v.Author != "" && rightsKey(v.Author) != rightsKey(author) {
			continue
		}
		u, e := url.Parse(v.URL)
		if e != nil || !validRightsURL(v.URL) || u.Host != "battleofthebits.com" || !strings.HasPrefix(u.Path, "/arena/Entry/") || u.Port() != "" || path.Base(strings.TrimRight(u.Path, "/")) != v.ID {
			continue
		}
		date := ""
		if parsed, e := time.Parse("2006-01-02 15:04:05", v.Date); e == nil {
			date = " · дата работы: " + parsed.Format("2006-01-02")
		}
		h := archiveHint{Provider: "Battle of the Bits", Source: v.URL, Author: trimRightsText(v.Author, 160), Status: "identity", Text: trimRightsText(v.Title+" — "+v.Author+date+" · Совпадение метаданных; проверьте оригинал и условия лицензии на странице работы", 1000)}
		if cookiePath := os.Getenv("RUNEAMP_BOTB_COOKIE_FILE"); cookiePath != "" {
			license, err := botbCardLicense(ctx, c, v.URL, cookiePath)
			if err != nil {
				out = append(out, h, archiveHint{Provider: "Battle of the Bits", Status: "error", Text: err.Error()})
				return out
			}
			h.Status, h.License = "review", license
			h.Text = trimRightsText(v.Title+" — "+v.Author+date+" · Лицензия карточки "+license+"; идентичность оригинала не подтверждена", 1000)
		}
		out = append(out, h)
		if len(out) >= 5 {
			break
		}
	}
	if len(out) == 0 {
		return status("not-found")
	}
	return out
}

func (a *App) catalogRightsLookup(id string, in rightsLookup) []archiveHint {
	name := catalogProviderName(id)
	fail := []archiveHint{{Provider: name, Status: "error"}}
	title, author, filename := rightsSearchTerms(in.Track)
	filename = rightsKey(filename)
	title = rightsKey(title)
	author = rightsKey(author)
	// STIL paths are matched by the complete archive-relative path, not
	// a bare SID filename; no SID songlength MD5 is treated as file MD5.
	hvscPath := ""
	if id == "hvsc" && in.Track.Format == "sid" {
		p := "/" + strings.TrimLeft(strings.ReplaceAll(in.Track.Path, "\\", "/"), "/")
		for _, prefix := range []string{"/musicians/", "/demos/", "/games/"} {
			if i := strings.Index(strings.ToLower(p), prefix); i >= 0 {
				hvscPath = strings.ToLower(p[i:])
				break
			}
		}
	}
	const columns = "source,license,evidence,display_author,archive_path,sha,md5"
	var queries []string
	var args []any
	add := func(where string, values ...any) {
		queries = append(queries, "SELECT "+columns+" FROM rights_catalog WHERE provider=coalesce((SELECT storage FROM rights_catalog_active WHERE provider=?),?) AND "+where)
		args = append(args, id, id)
		args = append(args, values...)
	}
	if in.SHA != "" {
		add("sha<>'' AND sha=?", in.SHA)
	}
	if in.MD5 != "" {
		add("md5<>'' AND md5=?", in.MD5)
	}
	if hvscPath != "" {
		add("archive_path<>'' AND archive_path=?", hvscPath)
	}
	if id != "hvsc" && id != "modland" {
		if filename != "" {
			add("filename<>'' AND filename=? AND (format='' OR format=?)", filename, in.Track.Format)
		}
		if title != "" && author != "" {
			add("title<>'' AND title=? AND author=? AND (format='' OR format=?)", title, author, in.Track.Format)
		}
	}
	if len(queries) == 0 {
		return []archiveHint{{Provider: name, Status: "not-found"}}
	}
	// Each subquery is bounded, so a common filename cannot cause an
	// unbounded result set. UNION eliminates duplicate matches.
	for i, q := range queries {
		queries[i] = "SELECT * FROM (" + q + " LIMIT 6)"
	}
	rows, e := a.db.Query(strings.Join(queries, " UNION ")+" LIMIT 6", args...)

	if e != nil {
		return fail
	}
	defer rows.Close()
	out := []archiveHint{}
	var siteHints []archiveHint
	for rows.Next() {
		var src, license, evidence, author, p, sha, md string
		if e = rows.Scan(&src, &license, &evidence, &author, &p, &sha, &md); e != nil {
			return fail
		}
		match := "По метаданным"
		if sha != "" && sha == in.SHA {
			match = "По SHA-256"
		} else if md != "" && md == in.MD5 {
			match = "По MD5"
		} else if hvscPath != "" && p == hvscPath {
			match = "По пути HVSC"
		}
		h := archiveHint{Provider: name, Source: src, Author: author, Text: trimRightsText(match+" · "+evidence, 1400), Status: "identity"}
		// Even an imported SHA-256 is only a provenance lead: catalog data
		// may have been collected by a third party without authority.
		if license != "" {
			h.License = license
			h.Status = "candidate"
		}
		if id != "modland" && h.License == "" && retroLicenseHint(evidence) != "" {
			h.License = retroLicenseHint(evidence)
			h.Status = "review"
		}
		out = append(out, h)
		if id == "demozoo" && author != "" && rightsKey(author) == rightsKey(in.Track.Author) {
			for _, line := range strings.Split(evidence, "\n") {
				raw, ok := strings.CutPrefix(line, "Сайт автора: ")
				if !ok {
					continue
				}
				if _, valid := authorPageURL(raw); valid && len(siteHints) < 3 {
					siteHints = append(siteHints, archiveHint{Provider: name, Source: raw, Author: author, Status: "identity", Text: "Ссылка из профиля автора; подтвердите принадлежность перед анализом сайта"})
				}
			}
		}
	}
	if rows.Err() != nil {
		return fail
	}
	if len(out) > 5 {
		out = out[:5]
		out = append(out, archiveHint{Provider: name, Status: "review", Text: "Более пяти совпадений; проверьте происхождение"})
	}
	if len(out) == 0 {
		return []archiveHint{{Provider: name, Status: "not-found"}}
	}
	return append(out, siteHints...)
}

type authorGrant struct {
	ID       int64  `json:"id"`
	Author   string `json:"author"`
	Format   string `json:"format"`
	License  string `json:"license"`
	Source   string `json:"source"`
	Evidence string `json:"evidence"`
	Created  int64  `json:"created"`
}

func (a *App) authorRightsLookup(in rightsLookup) []archiveHint {
	author := rightsKey(in.Track.Author)
	if author == "" {
		return []archiveHint{{Provider: "Разрешения авторов", Status: "not-found"}}
	}
	rows, e := a.db.Query("SELECT author,format,license,source,evidence FROM rights_author_grants WHERE author_key=? AND (format='' OR format=?) ORDER BY id LIMIT 6", author, in.Track.Format)
	if e != nil {
		return []archiveHint{{Provider: "Разрешения авторов", Status: "error"}}
	}
	defer rows.Close()
	out := []archiveHint{}
	for rows.Next() {
		var g authorGrant
		if rows.Scan(&g.Author, &g.Format, &g.License, &g.Source, &g.Evidence) != nil {
			return []archiveHint{{Provider: "Разрешения авторов", Status: "error"}}
		}
		out = append(out, archiveHint{Provider: "Разрешения авторов", Source: g.Source, Author: g.Author, License: g.License, Status: "candidate", Text: "Правило автора · " + g.Evidence + " · Подтвердите личность автора и область разрешения"})
	}
	if rows.Err() != nil {
		return []archiveHint{{Provider: "Разрешения авторов", Status: "error"}}
	}
	if len(out) > 5 {
		out = out[:5]
		out = append(out, archiveHint{Provider: "Разрешения авторов", Status: "review", Text: "Несколько правил для автора"})
	}
	if len(out) == 0 {
		return []archiveHint{{Provider: "Разрешения авторов", Status: "not-found"}}
	}
	return out
}
func (a *App) rightsProviderList(c *http.Client, zc *zxClient) []rightsProvider {
	key := os.Getenv("RUNEAMP_MODARCHIVE_API_KEY")
	out := []rightsProvider{
		{ID: "zxart", Name: "ZX-Art", Enabled: true, Lookup: func(ctx context.Context, in rightsLookup) []archiveHint {
			return a.rightsArchiveCached("zx:identity-v2:"+in.SHA, func() []archiveHint {
				h := a.zxArchiveLookup(ctx, c, in.SHA)
				if len(h) == 1 && h[0].Status == "not-found" {
					a.verifyZXRightsCandidates(ctx, in.Track, in.SHA, zc)
					h = a.zxArchiveLookup(ctx, c, in.SHA)
				}
				return h
			})
		}},
		{ID: "modarchive", Name: "Mod Archive", Enabled: key != "", Lookup: func(ctx context.Context, in rightsLookup) []archiveHint {
			return a.rightsArchiveCached("mod:verified-v2:"+in.SHA+":"+fmt.Sprint(key != ""), func() []archiveHint { return modArchiveLookupVerified(ctx, c, key, in.MD5, in.SHA, in.Track.Size) })
		}},
	}
	counts := map[string]int{}
	if rows, e := a.db.Query("SELECT provider,count FROM rights_catalog_state"); e == nil {
		for rows.Next() {
			var id string
			var n int
			if rows.Scan(&id, &n) == nil {
				counts[id] = n
			}
		}
		rows.Close()
	}
	for _, p := range catalogProviders {
		id := p.ID
		out = append(out, rightsProvider{ID: id, Name: p.Name, Enabled: counts[id] > 0, Available: officialCatalogFormats[id] != "" || counts[id] > 0, Local: true, Lookup: func(_ context.Context, in rightsLookup) []archiveHint { return a.catalogRightsLookup(id, in) }})
	}
	var trusted int
	_ = a.db.QueryRow("SELECT count(*) FROM rights_trusted_manifests WHERE revoked=0").Scan(&trusted)
	out = append(out, rightsProvider{ID: "trusted-manifest", Name: "Доверенные каталоги", Enabled: trusted > 0, Available: trusted > 0, Local: true, Lookup: func(_ context.Context, in rightsLookup) []archiveHint { return a.trustedRightsLookup(in) }})
	var grants int
	_ = a.db.QueryRow("SELECT count(*) FROM rights_author_grants").Scan(&grants)
	out = append(out, rightsProvider{ID: "authors", Name: "Разрешения авторов", Enabled: grants > 0, Local: true, Lookup: func(_ context.Context, in rightsLookup) []archiveHint { return a.authorRightsLookup(in) }})
	out = append(out, rightsProvider{ID: "botb", Name: "Battle of the Bits", Enabled: os.Getenv("RUNEAMP_RIGHTS_BOTB") == "1", Lookup: func(ctx context.Context, in rightsLookup) []archiveHint {
		title, author, file := rightsSearchTerms(in.Track)
		return a.rightsArchiveCached("botb:v2:"+fmt.Sprint(os.Getenv("RUNEAMP_BOTB_COOKIE_FILE") != "")+":"+rightsDigest(title+"\x00"+author+"\x00"+file+"\x00"+in.Track.Format), func() []archiveHint { return botbRightsLookup(ctx, c, in.Track) })
	}})
	out = append(out, a.directRightsProviders(c)...)
	var siteCount int
	_ = a.db.QueryRow("SELECT count(*) FROM rights_author_sites").Scan(&siteCount)
	out = append(out, rightsProvider{ID: "author-web", Name: "Сайты авторов", Enabled: siteCount > 0, Lookup: func(ctx context.Context, in rightsLookup) []archiveHint { return a.authorSitesLookup(ctx, in) }})

	endpoint := searxEndpoint()
	out = append(out, rightsProvider{ID: "searxng", Name: "SearXNG", Enabled: endpoint != "", Lookup: func(ctx context.Context, in rightsLookup) []archiveHint {
		title, author, _ := rightsSearchTerms(in.Track)
		return a.rightsArchiveCached("searxng:"+rightsDigest(endpoint+"\x00"+title+"\x00"+author+"\x00"+in.Track.Format), func() []archiveHint { return searxRightsLookup(ctx, c, endpoint, in.Track) })
	}})
	switches := map[string]bool{}
	if rows, e := a.db.Query("SELECT provider,enabled FROM rights_provider_switches"); e == nil {
		for rows.Next() {
			var id string
			var enabled bool
			if rows.Scan(&id, &enabled) == nil {
				switches[id] = enabled
			}
		}
		rows.Close()
	}
	for i := range out {
		p := &out[i]
		p.Available = p.Available || p.Enabled || p.ID == "botb"
		if rightProviderDisabled(p.ID) {
			p.Available = false
		}
		if enabled, ok := switches[p.ID]; ok {
			p.Enabled = enabled
		}
		p.Enabled = p.Enabled && p.Available
	}

	return out
}
func (a *App) providerStats(id string, hints []archiveHint) {
	found, candidate, failed := 0, 0, 0
	block := false
	for _, h := range hints {
		switch h.Status {
		case "candidate", "review":
			candidate = 1
			found = 1
		case "identity", "search-hit", "archive-only", "no-license":
			found = 1
		case "error":
			failed = 1
			block = true
		case "query-error":
			failed = 1
		}
	}
	now := time.Now().Unix()
	until := int64(0)
	if block {
		until = now + 600
	}
	_, _ = a.db.Exec(`INSERT INTO rights_provider_stats(provider,lookups,matches,candidates,errors,last_attempt,blocked_until) VALUES(?,1,?,?,?,?,?)
 ON CONFLICT(provider) DO UPDATE SET lookups=lookups+1,matches=matches+excluded.matches,candidates=candidates+excluded.candidates,errors=errors+excluded.errors,last_attempt=excluded.last_attempt,blocked_until=excluded.blocked_until`, id, found, candidate, failed, now, until)
}
func (a *App) lookupRightsProviders(ctx context.Context, c *http.Client, zc *zxClient, in rightsLookup) []archiveHint {
	out := []archiveHint{}
	for _, p := range a.rightsProviderList(c, zc) {
		if ctx.Err() != nil {
			break
		}
		if rightProviderDisabled(p.ID) {
			continue
		}
		if p.ID == "modarchive" && formatInfo(in.Track.Format).Family != "tracker" {
			continue
		}
		if p.ID == "hvsc" && in.Track.Format != "sid" {
			continue
		}
		// Do not change the legacy behavior of unconfigured Mod Archive;
		// other optional sources are absent until configured.
		if !p.Enabled {
			if p.ID == "modarchive" && !p.Available {
				out = append(out, archiveHint{Provider: p.Name, Status: "not-configured"})
			}
			continue
		}
		// Online discovery is a fallback once stronger evidence is available.
		// Local catalog and author evidence still participates in conflicts.
		if p.ID == "botb" || p.ID == "searxng" || strings.HasSuffix(p.ID, "-api") {
			if _, ok := automaticRight(in.Track, nil, out); ok {
				continue
			}
		}
		if p.Local && officialCatalogFormats[p.ID] != "" {
			var n int
			_ = a.db.QueryRow("SELECT count FROM rights_catalog_state WHERE provider=?", p.ID).Scan(&n)
			if n == 0 {
				out = append(out, archiveHint{Provider: p.Name, Status: "error", Text: "Локальный каталог ещё не загружен; запустите автообновление"})
				continue
			}
		}
		if !p.Local {
			var until int64
			if a.db.QueryRow("SELECT blocked_until FROM rights_provider_stats WHERE provider=?", p.ID).Scan(&until) == nil && until > time.Now().Unix() {
				out = append(out, archiveHint{Provider: p.Name, Status: "backoff", Text: "Временная пауза после ошибки источника"})
				continue
			}
		}
		in.Refs = out
		hints := p.Lookup(ctx, in)
		if ctx.Err() != nil {
			break
		}
		a.providerStats(p.ID, hints)
		out = append(out, hints...)
		// A unique catalog attribution helps search anonymous modules. Never
		// overwrite an existing author, or guess from multiple conflicting names.
		if in.Track.Author == "" && p.ID == "modland" {
			names := map[string]string{}
			for _, h := range hints {
				if h.Author != "" {
					names[rightsKey(h.Author)] = h.Author
				}
			}
			if len(names) == 1 {
				for _, v := range names {
					in.Track.Author = v
				}
			}
		}
	}
	return out
}

type rightsProviderView struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Enabled        bool   `json:"enabled"`
	Local          bool   `json:"local"`
	Count          int    `json:"count"`
	Updated        int64  `json:"updated"`
	Lookups        int64  `json:"lookups"`
	Matches        int64  `json:"matches"`
	Candidates     int64  `json:"candidates"`
	Errors         int64  `json:"errors"`
	Backoff        int64  `json:"backoff"`
	Available      bool   `json:"available"`
	Official       bool   `json:"official"`
	RefreshError   string `json:"refreshError,omitempty"`
	RefreshAttempt int64  `json:"refreshAttempt,omitempty"`
}

func (a *App) rightsProvidersView(w http.ResponseWriter, r *http.Request) {
	if r.Method == "PUT" {
		var v struct {
			ID      string
			Enabled bool
		}
		if !readQuery(w, r, &v, 4096) {
			return
		}
		if !a.rightsSearchMu.TryLock() {
			fail(w, 409, "Выполняется поиск или импорт")
			return
		}
		defer a.rightsSearchMu.Unlock()
		var state string
		if e := a.db.QueryRow("SELECT state FROM rights_search_job WHERE id=1").Scan(&state); e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		if a.rightsSearchCancel != nil || state == "running" || state == "paused" {
			fail(w, 409, "Остановите или отмените текущее задание")
			return
		}
		found := false
		for _, p := range a.rightsProviderList(nil, nil) {
			if p.ID == v.ID {
				found = true
				if v.Enabled && !p.Available {
					fail(w, 400, "Источник не настроен")
					return
				}
				break
			}
		}
		if !found {
			fail(w, 400, "Неизвестный источник")
			return
		}
		if _, e := a.db.Exec("INSERT INTO rights_provider_switches(provider,enabled) VALUES(?,?) ON CONFLICT(provider) DO UPDATE SET enabled=excluded.enabled", v.ID, v.Enabled); e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
	}

	out := []rightsProviderView{}
	for _, p := range a.rightsProviderList(nil, nil) {
		v := rightsProviderView{ID: p.ID, Name: p.Name, Enabled: p.Enabled, Available: p.Available, Local: p.Local, Official: officialCatalogFormats[p.ID] != ""}
		_ = a.db.QueryRow("SELECT attempted,error FROM rights_catalog_refresh WHERE provider=?", p.ID).Scan(&v.RefreshAttempt, &v.RefreshError)
		_ = a.db.QueryRow("SELECT count,updated FROM rights_catalog_state WHERE provider=?", p.ID).Scan(&v.Count, &v.Updated)
		if p.ID == "trusted-manifest" {
			_ = a.db.QueryRow("SELECT count(*),coalesce(max(m.created),0) FROM rights_trusted_grants g JOIN rights_trusted_manifests m ON m.id=g.manifest_id WHERE m.revoked=0").Scan(&v.Count, &v.Updated)
		}
		if p.ID == "authors" {
			_ = a.db.QueryRow("SELECT count(*) FROM rights_author_grants").Scan(&v.Count)
		}
		if p.ID == "author-web" {
			_ = a.db.QueryRow("SELECT count(*) FROM rights_author_sites").Scan(&v.Count)
		}
		_ = a.db.QueryRow("SELECT lookups,matches,candidates,errors,blocked_until FROM rights_provider_stats WHERE provider=?", p.ID).Scan(&v.Lookups, &v.Matches, &v.Candidates, &v.Errors, &v.Backoff)
		out = append(out, v)
	}
	respond(w, out)
}
func (a *App) rightsAuthorGrants(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		if !a.rightsSearchMu.TryLock() {
			fail(w, 409, "Выполняется поиск или импорт")
			return
		}
		defer a.rightsSearchMu.Unlock()
		var state string
		if e := a.db.QueryRow("SELECT state FROM rights_search_job WHERE id=1").Scan(&state); e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		if a.rightsSearchCancel != nil || state == "running" || state == "paused" {
			fail(w, 409, "Завершите или отмените текущее задание поиска")
			return
		}
	}

	if r.Method == "POST" {
		var g authorGrant
		if !readQuery(w, r, &g, 16384) {
			return
		}
		g.Author = strings.TrimSpace(g.Author)
		g.Format = strings.ToLower(strings.TrimSpace(g.Format))
		g.Evidence = strings.TrimSpace(g.Evidence)
		if len(g.Author) < 2 || len(g.Author) > 256 || len(g.Format) > 16 || g.Format != "" && formatInfo(g.Format).Family == "" || !validLicense(g.License) || g.License == "unknown" || g.License == "reserved" || !validRightsURL(g.Source) || len(g.Evidence) < 10 || len(g.Evidence) > 4096 {
			fail(w, 400, "Укажите автора, формат (необязательно), лицензию, HTTPS-источник и точную область разрешения")
			return
		}
		res, e := a.db.Exec("INSERT INTO rights_author_grants(author,author_key,format,license,source,evidence,created) SELECT ?,?,?,?,?,?,? WHERE (SELECT count(*) FROM rights_author_grants)<10000", g.Author, rightsKey(g.Author), g.Format, g.License, g.Source, g.Evidence, time.Now().Unix())
		if e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		n, e := res.RowsAffected()
		if e != nil || n != 1 {
			fail(w, 409, "Лимит правил")
			return
		}
	} else if r.Method == "DELETE" {
		var p struct{ ID int64 }
		if !readQuery(w, r, &p, 4096) {
			return
		}
		if p.ID <= 0 {
			fail(w, 400, "Некорректное правило")
			return
		}
		res, e := a.db.Exec("DELETE FROM rights_author_grants WHERE id=?", p.ID)
		if e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		n, e := res.RowsAffected()
		if e != nil || n != 1 {
			fail(w, 404, "Правило не найдено")
			return
		}
	}
	rows, e := a.db.Query("SELECT id,author,format,license,source,evidence,created FROM rights_author_grants ORDER BY id DESC LIMIT 200")
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	defer rows.Close()
	out := []authorGrant{}
	for rows.Next() {
		var g authorGrant
		if e = rows.Scan(&g.ID, &g.Author, &g.Format, &g.License, &g.Source, &g.Evidence, &g.Created); e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		out = append(out, g)
	}
	if rows.Err() != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	respond(w, out)
}
