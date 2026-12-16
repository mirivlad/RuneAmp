package main

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// External evidence is always a suggestion, never a grant. Only explicit
// per-work license fields/sections are read, never footer or site terms.
type archiveHint struct {
	TrustedManifest int64  `json:"trustedManifest,omitempty"`
	Provider        string `json:"provider"`
	Source          string `json:"source,omitempty"`
	License         string `json:"license,omitempty"`
	Text            string `json:"text,omitempty"`
	Status          string `json:"status"`
	Exact           bool   `json:"exact,omitempty"`
	Author          string `json:"author,omitempty"`
}

var licenseSection = regexp.MustCompile("(?is)<h[23]\\b[^>]*>[^<]*(?:<img\\b[^>]*>\\s*)?(?:&nbsp;|\\s)*(?:License|Licence|Лицензия)\\s*</h[23]>\\s*<ul\\b[^>]*>(.*?)</ul>")
var htmlTag = regexp.MustCompile("(?s)<[^>]*>")
var licenseAnchor = regexp.MustCompile("(?is)href\\s*=\\s*[\"'](https?://creativecommons\\.org/[^\"' <>]+)[\"']")

func archiveLicense(raw string) string {
	raw = strings.TrimSpace(html.UnescapeString(raw))
	if strings.Contains(strings.ToLower(raw), "by-nd") || strings.Contains(strings.ToLower(raw), "by-nc-nd") {
		return ""
	}
	if strings.EqualFold(raw, "Public Domain") || strings.EqualFold(raw, "Licensed under the Public Domain license") || strings.Contains(strings.ToLower(raw), "creativecommons.org/publicdomain/mark/1.0") || strings.Contains(strings.ToLower(raw), "creativecommons.org/licenses/publicdomain/") {
		return "public-domain"
	}
	return detectLicense(raw)
}

// Only a standalone structured license identifier or canonical CC URL
// is suitable for automatic use. Prose may describe an exception.
func explicitArchiveLicense(raw, license string) bool {
	raw = strings.TrimSpace(raw)
	if raw == license || raw == "SPDX-License-Identifier: "+license {
		return true
	}
	if license == "public-domain" {
		return strings.EqualFold(raw, "Public Domain")
	}
	if license == "CC0-1.0" {
		return strings.TrimRight(raw, "/") == "https://creativecommons.org/publicdomain/zero/1.0"
	}
	if strings.HasPrefix(license, "CC-BY-") {
		suffix := strings.ToLower(strings.TrimPrefix(license, "CC-"))
		i := strings.LastIndex(suffix, "-")
		if i > 0 {
			return strings.TrimRight(raw, "/") == "https://creativecommons.org/licenses/"+suffix[:i]+"/"+suffix[i+1:]
		}
	}
	return false
}
func modArchiveHint(page, source string) archiveHint {
	h := archiveHint{Provider: "Mod Archive", Source: source, Status: "no-license"}
	sections := licenseSection.FindAllStringSubmatch(page, 2)
	if len(sections) == 0 {
		return h
	}
	if len(sections) != 1 {
		h.Status = "review"
		h.Text = "Несколько разделов лицензии"
		return h
	}
	m := sections[0]
	h.Text = strings.Join(strings.Fields(html.UnescapeString(htmlTag.ReplaceAllString(m[1], " "))), " ")
	// Preserve older CC versions as evidence, never silently upgrade them.
	links := licenseAnchor.FindAllStringSubmatch(m[1], -1)
	for _, link := range links {
		h.Text += " " + html.UnescapeString(link[1])
	}
	if len(links) > 1 {
		h.Status = "review"
		return h
	}
	if len([]rune(h.Text)) > 1000 {
		h.Text = string([]rune(h.Text)[:1000])
		h.Status = "review"
		return h
	}
	h.License = archiveLicense(h.Text)
	if strings.Contains(strings.ToLower(h.Text), "mod archive distribution") {
		h.License = ""
		h.Status = "archive-only"
		return h
	}
	if h.License != "" {
		h.Status = "candidate"
		h.Author = modArchiveRegisteredAuthor(page)
	} else {
		h.Status = "review"
	}
	return h
}

// Only the registered artist section, not uploader, commenter or title.
var modArchiveArtists = regexp.MustCompile(`(?is)<h2\b[^>]*>\s*<img\b[^>]*>\s*Registered Artist\(s\):\s*</h2>\s*<ul\b[^>]*>(.*?)</ul>`)
var modArchiveArtistLink = regexp.MustCompile(`(?is)<a\b[^>]*href=["']member\.php\?[0-9]+["'][^>]*>([^<]+)</a>`)

func modArchiveRegisteredAuthor(page string) string {
	sections := modArchiveArtists.FindAllStringSubmatch(page, 2)
	if len(sections) != 1 {
		return ""
	}
	links := modArchiveArtistLink.FindAllStringSubmatch(sections[0][1], 2)
	if len(links) != 1 {
		return ""
	}
	a := strings.TrimSpace(html.UnescapeString(links[0][1]))
	if a == "" || len([]rune(a)) > 160 || strings.ContainsAny(a, "\r\n\t") {
		return ""
	}
	return a
}
func modArchiveExplicitPublicGrant(h archiveHint) bool {
	if h.Status != "candidate" {
		return false
	}
	if h.License == "public-domain" {
		return h.Text == "Licensed under the Public Domain license" ||
			h.Text == "Licensed under the Public Domain license https://creativecommons.org/licenses/publicdomain/" ||
			h.Text == "Licensed under the Public Domain license https://creativecommons.org/publicdomain/mark/1.0/"
	}
	if h.License == "CC0-1.0" {
		return h.Text == "Licensed under the CC0 license https://creativecommons.org/publicdomain/zero/1.0/" ||
			h.Text == "Licensed under the CC0 license https://creativecommons.org/publicdomain/zero/1.0"
	}
	if strings.HasPrefix(h.License, "CC-BY-") && h.Author != "" {
		fields := strings.Fields(h.Text)
		if len(fields) < 2 {
			return false
		}
		u := fields[len(fields)-1]
		if !explicitArchiveLicense(u, h.License) || !strings.HasPrefix(u, "https://creativecommons.org/licenses/") {
			return false
		}
		// Require the precise archive template, not arbitrary prose containing
		// a CC URL. No version inference or broad archive license.
		label := strings.Join(fields[:len(fields)-1], " ")
		for _, p := range []struct{ id, label string }{
			{"CC-BY-NC-SA-", "Attribution Non-commercial Share Alike"},
			{"CC-BY-SA-", "Attribution Share Alike"},
			{"CC-BY-NC-", "Attribution Non-commercial"},
			{"CC-BY-", "Attribution"},
		} {
			if strings.HasPrefix(h.License, p.id) {
				version := strings.TrimPrefix(h.License, p.id)
				return label == "Licensed under the "+p.label+" license" || label == "Licensed under the CC "+strings.TrimSuffix(strings.TrimPrefix(p.id, "CC-"), "-")+" "+version
			}
		}
	}
	return false
}

type archiveModule struct {
	ID  int64  `xml:"id"`
	MD5 string `xml:"md5"`
}
type archiveXML struct {
	Modules []archiveModule `xml:"module"`
	Error   string          `xml:"error"`
}

type archiveHTTPError struct{ Code int }

func (e archiveHTTPError) Error() string {
	return fmt.Sprintf("Архив вернул HTTP %d", e.Code)
}

type archiveSizeError struct{ Message string }

func (e archiveSizeError) Error() string { return e.Message }

type archiveNetworkError struct{ Message string }

func (e archiveNetworkError) Error() string { return e.Message }
func archiveNetworkFailure(e error) error {
	var dns *net.DNSError
	var ne net.Error
	var cert x509.UnknownAuthorityError
	var host x509.HostnameError
	switch {
	case errors.Is(e, context.Canceled):
		return archiveNetworkError{"Запрос отменён"}
	case errors.Is(e, context.DeadlineExceeded):
		return archiveNetworkError{"Истёк таймаут запроса"}
	case errors.As(e, &dns):
		return archiveNetworkError{"Не удалось разрешить DNS-имя архива"}
	case errors.As(e, &cert) || errors.As(e, &host):
		return archiveNetworkError{"Ошибка проверки TLS-сертификата архива"}
	case errors.As(e, &ne) && ne.Timeout():
		return archiveNetworkError{"Истёк сетевой таймаут"}
	case errors.Is(e, io.ErrUnexpectedEOF):
		return archiveNetworkError{"Архив прервал передачу данных"}
	default:
		return archiveNetworkError{"Ошибка сетевого соединения с архивом"}
	}
}

// Known public archive redirects only. Never transfer API credentials or
// follow arbitrary discovered URLs, downgrade TLS or access another origin.
func archiveRedirect(r *http.Request, via []*http.Request) error {
	if len(via) == 0 || len(via) > 4 || r.URL.Scheme != "https" || r.URL.User != nil || r.URL.Port() != "" || r.Method != "GET" {
		return http.ErrUseLastResponse
	}
	first := via[0]
	if first.Header.Get("Authorization") != "" || first.URL.Scheme != "https" || first.URL.User != nil || first.URL.Port() != "" {
		return http.ErrUseLastResponse
	}
	from, to := first.URL.Hostname(), r.URL.Hostname()
	switch from {
	case "zxart.ee":
		if to == from {
			return nil
		}
	case "ftp.modland.com", "modland.com":
		if to == "ftp.modland.com" || to == "modland.com" {
			if r.URL.Path == "/pub/documents/allmods_md5.zip" && r.URL.RawQuery == "" {
				return nil
			}
		}
	}
	return http.ErrUseLastResponse
}
func archiveGet(ctx context.Context, c *http.Client, raw string, limit int64) ([]byte, error) {
	req, e := http.NewRequestWithContext(ctx, "GET", raw, nil)
	if e != nil {
		return nil, errors.New("Некорректный адрес архива")
	}
	req.Header.Set("User-Agent", "RuneAmp rights lookup (+https://github.com/mirivlad/RuneAmp)")
	resp, e := c.Do(req)
	if e != nil {
		return nil, archiveNetworkFailure(e)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, archiveHTTPError{resp.StatusCode}
	}
	if resp.ContentLength > limit {
		return nil, archiveSizeError{fmt.Sprintf("Размер ответа %d байт превышает лимит %d байт", resp.ContentLength, limit)}
	}
	b, e := io.ReadAll(io.LimitReader(catalogDownloadBody(ctx, resp.Body, resp.ContentLength), limit+1))
	if e != nil {
		return nil, archiveNetworkFailure(e)
	}
	if int64(len(b)) > limit {
		return nil, archiveSizeError{fmt.Sprintf("Ответ превышает лимит %d байт", limit)}
	}
	return b, nil
}
func archiveClient() *http.Client {
	return &http.Client{Timeout: 12 * time.Second, CheckRedirect: archiveRedirect}
}

// Each domain has an independent request clock. Requests to separate
// archives can overlap; requests within one archive retain their spacing.
type rightsHostClock struct {
	token chan struct{}
	next  time.Time
}
type rightsSearchTransport struct {
	mu    sync.Mutex
	hosts map[string]*rightsHostClock
	base  http.RoundTripper
}

func rightsRequestDomain(host string) string {
	for _, domain := range []string{"scene.org", "modarchive.org", "zxart.ee", "demozoo.org", "battleofthebits.com", "csdb.dk", "amp.dascene.net"} {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return domain
		}
	}
	return host
}
func rightsRequestGap(domain, path string) time.Duration {
	switch domain {
	case "demozoo.org", "battleofthebits.com":
		return 10 * time.Second
	case "scene.org", "csdb.dk", "amp.dascene.net":
		return 5 * time.Second
	}
	if strings.HasSuffix(path, "/search") {
		return 5 * time.Second
	}
	return time.Second
}
func (t *rightsSearchTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	domain := rightsRequestDomain(r.URL.Hostname())
	t.mu.Lock()
	if t.hosts == nil {
		t.hosts = map[string]*rightsHostClock{}
	}
	clock := t.hosts[domain]
	if clock == nil {
		clock = &rightsHostClock{token: make(chan struct{}, 1)}
		t.hosts[domain] = clock
	}
	t.mu.Unlock()
	select {
	case clock.token <- struct{}{}:
	case <-r.Context().Done():
		return nil, r.Context().Err()
	}
	defer func() { <-clock.token }()
	if d := time.Until(clock.next); d > 0 {
		timer := time.NewTimer(d)
		defer timer.Stop()
		select {
		case <-r.Context().Done():
			return nil, r.Context().Err()
		case <-timer.C:
		}
	}
	clock.next = time.Now().Add(rightsRequestGap(domain, r.URL.Path))
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(r)
}

// Share per-host clocks across simultaneous search runs and manual lookups.
var globalRightsSearchTransport = &rightsSearchTransport{}

func searchArchiveClient() *http.Client {
	c := archiveClient()
	c.Transport = globalRightsSearchTransport
	return c
}

func modArchiveLookup(ctx context.Context, c *http.Client, key, md5sum string) []archiveHint {
	return modArchiveLookupVerified(ctx, c, key, md5sum, "", 0)
}

// MD5 locates the card; an explicit per-work grant is only exact after
// comparing the SHA-256 of the original file. Never infer author or
// permission from archive-only distribution terms.
func modArchiveLookupVerified(ctx context.Context, c *http.Client, key, md5sum, sha string, size int64) []archiveHint {
	status := func(s string) []archiveHint { return []archiveHint{{Provider: "Mod Archive", Status: s}} }
	if key == "" {
		return status("not-configured")
	}
	q := url.Values{"key": {key}, "request": {"search"}, "type": {"hash"}, "query": {md5sum}}
	b, e := archiveGet(ctx, c, "https://api.modarchive.org/xml-tools.php?"+q.Encode(), 2<<20)
	if e != nil {
		return []archiveHint{{Provider: "Mod Archive", Status: "error", Text: e.Error()}}
	}
	var x archiveXML
	if xml.Unmarshal(b, &x) != nil || x.Error != "" {
		return status("error")
	}
	out := []archiveHint{}
	seen := map[int64]bool{}
	for _, m := range x.Modules {
		if m.ID <= 0 || seen[m.ID] || (m.MD5 != "" && !strings.EqualFold(m.MD5, md5sum)) {
			continue
		}
		seen[m.ID] = true
		if len(out) >= 5 {
			out = append(out, archiveHint{Provider: "Mod Archive", Status: "review", Text: "Более пяти карточек для одного MD5"})
			break
		}
		source := "https://modarchive.org/index.php?request=view_by_moduleid&query=" + strconv.FormatInt(m.ID, 10)
		b, e := archiveGet(ctx, c, source, 2<<20)
		if e != nil {
			out = append(out, archiveHint{Provider: "Mod Archive", Source: source, Status: "error", Text: e.Error()})
			continue
		}
		h := modArchiveHint(string(b), source)
		if sha != "" && size > 0 && size <= 16<<20 && strings.EqualFold(m.MD5, md5sum) && modArchiveExplicitPublicGrant(h) {
			// The archive publishes this direct download URL on its own pages.
			// No redirects, no keys in download URLs, and no files written to disk.
			raw, e := archiveGet(ctx, c, "https://api.modarchive.org/downloads.php?moduleid="+strconv.FormatInt(m.ID, 10), size)
			if e == nil && int64(len(raw)) == size {
				sum := sha256.Sum256(raw)
				if hex.EncodeToString(sum[:]) == sha {
					h.Exact = true
				} else {
					h.Status = "review"
					h.Text += " — SHA-256 оригинала не совпадает"
				}
			} else {
				h.Text += " — оригинал не удалось подтвердить"
			}
		}
		out = append(out, h)
	}
	if len(out) == 0 {
		return status("not-found")
	}
	return out
}

// Reuse exact original hash from existing ZX-Art catalog; no extra scraping of
// the whole archive. A metadata-only match is not proof of file identity.
func (a *App) zxArchiveLookup(ctx context.Context, _ *http.Client, sha string) []archiveHint {
	if sha == "" {
		return []archiveHint{{Provider: "ZX-Art", Status: "not-found"}}
	}
	rows, e := a.db.QueryContext(ctx, "SELECT record FROM zxart_catalog WHERE hash=? ORDER BY id LIMIT 6", sha)
	if e != nil {
		return []archiveHint{{Provider: "ZX-Art", Status: "error"}}
	}
	records := []zxRecord{}
	for rows.Next() {
		var raw string
		var v zxRecord
		if rows.Scan(&raw) == nil && json.Unmarshal([]byte(raw), &v) == nil && zxURL(v.URL, false) {
			records = append(records, v)
		}
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return []archiveHint{{Provider: "ZX-Art", Status: "error"}}
	}
	if len(records) == 0 {
		return []archiveHint{{Provider: "ZX-Art", Status: "not-found"}}
	}
	out := []archiveHint{}
	if len(records) > 5 {
		out = append(out, archiveHint{Provider: "ZX-Art", Status: "review", Text: "Более пяти карточек для одного оригинала"})
		records = records[:5]
	}
	for _, v := range records {
		h := archiveHint{Provider: "ZX-Art", Source: v.URL, Author: v.Author, Status: "identity", Text: "По SHA-256 · происхождение, не разрешение на распространение"}
		var license string
		_ = json.Unmarshal(v.License, &license)
		if license != "" {
			h.Text = license
			h.License = archiveLicense(license)
			h.Status = "review"
			if h.License != "" {
				h.Status = "candidate"
				// The archive has no documented license authority/schema. Even
				// an explicit field is a manual lead, never an automatic grant.
				h.Author = v.Author
			}
		}

		out = append(out, h)
	}
	return out
}

// If ZX-Art already has metadata candidates but their originals have not
// been hashed yet, verify a small selection against the actual local bytes.
// Reuse the catalog and its original download restrictions; never accept a
// filename/title match as a license. No full catalog fetch here.
func (a *App) verifyZXRightsCandidates(ctx context.Context, t Track, sha string, c *zxClient) {
	a.zxMu.Lock()
	running := a.zxCancel != nil
	a.zxMu.Unlock()
	if running {
		return
	}
	ids := map[int64]bool{}
	var raw string
	var m zxMatch
	if a.db.QueryRow("SELECT record FROM zxart_matches WHERE id=?", t.ID).Scan(&raw) == nil && json.Unmarshal([]byte(raw), &m) == nil {
		for _, v := range m.Records {
			if v.ID > 0 && len(ids) < 5 {
				ids[v.ID] = true
			}
		}
	}
	rows, e := a.db.Query("SELECT DISTINCT source_id FROM zxart_metadata WHERE id=? LIMIT 5", t.ID)
	if e == nil {
		for rows.Next() {
			var id int64
			if rows.Scan(&id) == nil && id > 0 && len(ids) < 5 {
				ids[id] = true
			}
		}
		rows.Close()
	}
	// Exact catalog name/title search is bounded. Prefer existing candidates.
	rows, e = a.db.Query(`SELECT id FROM zxart_catalog WHERE hash='' AND lower(json_extract(record,'$.type'))=? AND (lower(json_extract(record,'$.originalFileName'))=lower(?) OR (?<>'' AND lower(json_extract(record,'$.title'))=lower(?))) LIMIT 5`, t.Format, t.Name, t.Title, t.Title)
	if e == nil {
		for rows.Next() {
			var id int64
			if rows.Scan(&id) == nil && id > 0 && len(ids) < 5 {
				ids[id] = true
			}
		}
		rows.Close()
	}
	for id := range ids {
		if ctx.Err() != nil {
			return
		}
		var stored, oldHash string
		var rec zxRecord
		if a.db.QueryRow("SELECT record,hash FROM zxart_catalog WHERE id=?", id).Scan(&stored, &oldHash) != nil || oldHash != "" || json.Unmarshal([]byte(stored), &rec) != nil {
			continue
		}
		h, e := c.hash(ctx, rec)
		if e != nil {
			continue
		}
		// Avoid caching against a changed catalog row.
		_, _ = a.db.Exec("UPDATE zxart_catalog SET hash=? WHERE id=? AND record=?", h, id, stored)
		if h == sha {
			return
		}
	}
}
func (a *App) rightsArchiveCached(key string, lookup func() []archiveHint) []archiveHint {
	var raw string
	var hints []archiveHint
	if a.db.QueryRow("SELECT result FROM rights_archive_cache WHERE hash=? AND updated>?", key, time.Now().Add(-24*time.Hour).Unix()).Scan(&raw) == nil && json.Unmarshal([]byte(raw), &hints) == nil {
		return hints
	}
	hints = lookup()
	good := len(hints) > 0
	for _, h := range hints {
		if h.Status == "error" || h.Status == "backoff" || h.Status == "query-error" || (h.Provider == "ZX-Art" && h.Status == "not-found") {
			good = false
		}
	}
	if good {
		if b, e := json.Marshal(hints); e == nil {
			_, _ = a.db.Exec("INSERT INTO rights_archive_cache VALUES(?,?,?) ON CONFLICT(hash) DO UPDATE SET result=excluded.result,updated=excluded.updated", key, string(b), time.Now().Unix())
		}
	}
	return hints
}
func (a *App) rightsExternal(w http.ResponseWriter, r *http.Request) {
	var ids []string
	if !readQuery(w, r, &ids, 8192) {
		return
	}
	if len(ids) == 0 || len(ids) > 10 {
		fail(w, 400, "Максимум 10 треков для внешнего поиска")
		return
	}
	if !a.rightsLookupMu.TryLock() {
		fail(w, 429, "Внешний поиск уже выполняется")
		return
	}
	defer a.rightsLookupMu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	c := searchArchiveClient()
	zc := newZXClient()
	_, _ = a.db.Exec("DELETE FROM rights_archive_cache WHERE updated<?", time.Now().Add(-24*time.Hour).Unix())
	out := map[string][]archiveHint{}
	for _, id := range ids {
		if ctx.Err() != nil {
			out[id] = []archiveHint{{Provider: "Поиск", Status: "error"}}
			continue
		}
		t, f, e := a.get(id)
		if e != nil {
			continue
		}
		_, hints, err := a.lookupRightsForTrack(ctx, c, zc, t, f)
		if err != nil {
			continue
		}
		out[id] = hints

	}
	respond(w, out)
}

// The caller owns the lookup lock; this helper closes the opened file.
func (a *App) lookupRightsForTrack(ctx context.Context, c *http.Client, zc *zxClient, t Track, f *os.File) (string, []archiveHint, error) {
	sum, md5sum, e := rightsFileHashes(ctx, t, f)
	if e != nil {
		return "", nil, e
	}
	return sum, a.lookupRightsHashes(ctx, c, zc, t, sum, md5sum), nil
}

type rightsContextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r rightsContextReader) Read(b []byte) (int, error) {
	if e := r.ctx.Err(); e != nil {
		return 0, e
	}
	return r.r.Read(b)
}
func rightsFileHashes(ctx context.Context, t Track, f *os.File) (string, string, error) {
	sha, md := sha256.New(), md5.New()
	n, e := io.Copy(io.MultiWriter(sha, md), io.LimitReader(rightsContextReader{ctx: ctx, r: f}, t.Size+1))
	f.Close()
	if e == nil && n != t.Size {
		e = errors.New("Размер файла изменился")
	}
	if e != nil {
		return "", "", e
	}
	return hex.EncodeToString(sha.Sum(nil)), hex.EncodeToString(md.Sum(nil)), nil
}
func (a *App) lookupRightsHashes(ctx context.Context, c *http.Client, zc *zxClient, t Track, sum, md5sum string) []archiveHint {
	// Use the catalog's manually corrected and ZX-Art-enriched metadata
	// for name-based sources. The underlying file hashes are still decisive.
	tracks := []Track{t}
	if e := a.applyMetadata(tracks); e == nil {
		t = tracks[0]
	}
	return a.lookupRightsProviders(ctx, c, zc, rightsLookup{Track: t, SHA: sum, MD5: md5sum})
}
