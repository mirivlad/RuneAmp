package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/html"
)

type authorSite struct {
	ID      int64  `json:"id"`
	Author  string `json:"author"`
	URL     string `json:"url"`
	Created int64  `json:"created"`
}

func (a *App) initAuthorSites() error {
	_, e := a.db.Exec(`CREATE TABLE IF NOT EXISTS rights_author_sites(id INTEGER PRIMARY KEY AUTOINCREMENT,author TEXT NOT NULL,author_key TEXT NOT NULL,url TEXT NOT NULL,created INTEGER NOT NULL,UNIQUE(author_key,url));
 CREATE INDEX IF NOT EXISTS rights_author_sites_key ON rights_author_sites(author_key)`)
	return e
}
func authorPageURL(raw string) (*url.URL, bool) {
	u, e := url.Parse(raw)
	if e != nil || !validRightsURL(raw) || u.Fragment != "" || u.RawQuery != "" || u.Hostname() == "" || u.Port() != "" && u.Port() != "443" {
		return nil, false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if !strings.Contains(host, ".") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".internal") || net.ParseIP(host) != nil {
		return nil, false
	}
	return u, true
}

var authorBlockedNets = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2001::/23"), netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("64:ff9b:1::/48"), netip.MustParsePrefix("100::/64"),
}

func publicAuthorIP(ip netip.Addr) bool {
	if !ip.IsValid() {
		return false
	}
	ip = ip.Unmap()
	if ip.Is6() && !netip.MustParsePrefix("2000::/3").Contains(ip) {
		return false
	}
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() {
		return false
	}
	for _, p := range authorBlockedNets {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

// Dedicated transport: no proxy, cookies, credentials, redirects or DNS
// re-resolution between validation and connect. Resolve at each new dial.
func authorPageClient() *http.Client {
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, e := net.SplitHostPort(address)
			if e != nil || port != "443" {
				return nil, errors.New("unsupported address")
			}
			ips, e := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
			if e != nil || len(ips) == 0 {
				return nil, errors.New("DNS unavailable")
			}
			for _, ip := range ips {
				if !publicAuthorIP(ip) {
					return nil, errors.New("non-public DNS address")
				}
			}
			d := net.Dialer{Timeout: 8 * time.Second}
			return d.DialContext(ctx, network, net.JoinHostPort(ips[0].String(), port))
		},
		TLSHandshakeTimeout: 8 * time.Second, ResponseHeaderTimeout: 10 * time.Second, MaxResponseHeaderBytes: 32768, DisableKeepAlives: true,
	}
	return &http.Client{Transport: transport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

const authorAgent = "RuneAmp"

var authorRequestMu sync.Mutex
var authorRequestNext time.Time

func authorRequestWait(ctx context.Context) error {
	authorRequestMu.Lock()
	defer authorRequestMu.Unlock()
	if d := time.Until(authorRequestNext); d > 0 {
		timer := time.NewTimer(d)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}
	authorRequestNext = time.Now().Add(5 * time.Second)
	return nil
}
func authorHTTP(ctx context.Context, c *http.Client, raw string, limit int64) ([]byte, string, int, error) {
	if _, ok := authorPageURL(raw); !ok {
		return nil, "", 0, errors.New("invalid author URL")
	}
	req, e := http.NewRequestWithContext(ctx, "GET", raw, nil)
	if e != nil {
		return nil, "", 0, e
	}
	req.Header.Set("User-Agent", "RuneAmp rights lookup (+https://github.com/mirivlad/RuneAmp)")
	req.Header.Set("Accept", "text/html, text/plain;q=0.9, application/xhtml+xml;q=0.8")
	resp, e := c.Do(req)
	if e != nil {
		return nil, "", 0, errors.New("author website unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, "", resp.StatusCode, nil
	}
	media, _, e := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if e != nil {
		return nil, "", resp.StatusCode, errors.New("missing or invalid content type")
	}
	if media != "text/html" && media != "text/plain" && media != "application/xhtml+xml" {
		return nil, "", resp.StatusCode, errors.New("unsupported document type")
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if e != nil || int64(len(b)) > limit {
		return nil, "", resp.StatusCode, errors.New("author page too large")
	}
	return b, media, resp.StatusCode, nil
}

// Minimal robots parser: longest applicable matching rule; wildcard groups
// are used only when no RuneAmp-specific group exists. Unsupported/non-200
// robots files fail closed, except 404/410 (no robots file).
func authorRobotsAllowed(body, requestPath string) bool {
	type rule struct {
		pattern string
		allow   bool
	}
	groups := [][]rule{}
	agents := [][]string{}
	current := -1
	hadRules := false
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(strings.SplitN(line, "#", 2)[0])
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.TrimSpace(v)
		if k == "user-agent" {
			if current < 0 || hadRules {
				current++
				groups = append(groups, nil)
				agents = append(agents, nil)
				hadRules = false
			}
			agents[current] = append(agents[current], strings.ToLower(v))
		} else if current >= 0 && (k == "allow" || k == "disallow") {
			hadRules = true
			if v != "" {
				groups[current] = append(groups[current], rule{v, k == "allow"})
			}
		}
	}
	specific := false
	for _, g := range agents {
		for _, v := range g {
			if v == strings.ToLower(authorAgent) {
				specific = true
			}
		}
	}
	best := -1
	allowed := true
	for i, g := range agents {
		use := false
		for _, v := range g {
			if specific && v == strings.ToLower(authorAgent) || !specific && v == "*" {
				use = true
			}
		}
		if !use {
			continue
		}
		for _, r := range groups[i] {
			p := r.pattern
			end := strings.HasSuffix(p, "$")
			if end {
				p = strings.TrimSuffix(p, "$")
			}
			re := "^" + strings.ReplaceAll(regexp.QuoteMeta(p), "\\*", ".*")
			if end {
				re += "$"
			}
			if ok, _ := regexp.MatchString(re, requestPath); !ok {
				continue
			}
			n := len(strings.ReplaceAll(p, "*", ""))
			if n > best || n == best && r.allow {
				best = n
				allowed = r.allow
			}
		}
	}
	return allowed
}

func rightsHTMLText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node, int)
	walk = func(v *html.Node, depth int) {
		if depth > 80 || b.Len() > 12000 {
			return
		}
		if v.Type == html.ElementNode {
			switch v.Data {
			case "script", "style", "nav", "footer", "header", "aside", "noscript", "template", "form":
				return
			}
		}
		if v.Type == html.TextNode {
			b.WriteString(v.Data)
			b.WriteByte(' ')
		}
		for c := v.FirstChild; c != nil; c = c.NextSibling {
			walk(c, depth+1)
		}
	}
	walk(n, 0)
	return strings.Join(strings.Fields(b.String()), " ")
}
func nodeAttr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}
func authorLicenseText(s string) string {
	// Preserve custom permissions and negative notices as review candidates.
	// Generic copyright alone is not a license.
	if l := retroLicenseHint(s); l != "" {
		return l
	}
	lower := strings.ToLower(s)
	for _, p := range []string{"you may redistribute", "you may use", "permission to distribute", "free distribution", "may be distributed", "free to share", "noncommercial use", "non-commercial use", "all my music", "all our music", "разрешаю", "разрешается", "некоммерческое использование"} {
		if strings.Contains(lower, p) {
			return "unknown"
		}
	}
	return ""
}
func authorPageHints(data []byte, media, raw, author string) []archiveHint {
	out := []archiveHint{}
	seen := map[string]bool{}
	add := func(text, license string) {
		text = trimRightsText(text, 2000)
		if license == "" || text == "" || seen[text] || len(out) >= 8 {
			return
		}
		seen[text] = true
		out = append(out, archiveHint{Provider: "Сайты авторов", Source: raw, Author: author, License: license, Status: "review", Text: text})
	}
	if media == "text/plain" {
		for _, paragraph := range strings.Split(string(data), "\n\n") {
			add(paragraph, authorLicenseText(paragraph))
		}
	} else {
		doc, e := html.Parse(bytes.NewReader(data))
		if e != nil {
			return providerStatus("Сайты авторов", "error")
		}
		var walk func(*html.Node, int)
		walk = func(n *html.Node, depth int) {
			if depth > 80 || len(out) >= 8 {
				return
			}
			if n.Type == html.ElementNode {
				switch n.Data {
				case "script", "style", "nav", "footer", "header", "aside", "noscript", "template", "form":
					return
				}
				switch n.Data {
				case "p", "li", "pre", "blockquote", "dd", "td", "h2", "h3":
					s := rightsHTMLText(n)
					add(s, authorLicenseText(s))
				case "div", "section", "article":
					var parts []string
					for c := n.FirstChild; c != nil; c = c.NextSibling {
						if c.Type == html.TextNode {
							parts = append(parts, c.Data)
						}
					}
					s := strings.Join(parts, " ")
					add(s, authorLicenseText(s))
				case "a":
					rel := strings.Fields(strings.ToLower(nodeAttr(n, "rel")))
					isLicense := false
					for _, r := range rel {
						if r == "license" {
							isLicense = true
						}
					}
					href := nodeAttr(n, "href")
					context := rightsHTMLText(n)
					if n.Parent != nil {
						context = rightsHTMLText(n.Parent)
					}
					// Old artist pages often link CC deeds without rel=license.
					// Require a recognizable CC URL and a nearby licensing statement.
					lic := archiveLicense(href)
					if lic != "" && explicitArchiveLicense(href, lic) && (isLicense || authorLicenseText(context) != "" || strings.Contains(strings.ToLower(context), "creative commons")) {
						add(context+" — "+href, lic)
					}
				}
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c, depth+1)
			}
		}
		walk(doc, 0)
	}
	if len(out) == 0 {
		return []archiveHint{{Provider: "Сайты авторов", Source: raw, Author: author, Status: "no-license"}}
	}
	return out
}
func analyzeAuthorSite(ctx context.Context, c *http.Client, s authorSite) []archiveHint {
	const provider = "Сайты авторов"
	u, ok := authorPageURL(s.URL)
	if !ok {
		return providerStatus(provider, "error")
	}
	robots := (&url.URL{Scheme: "https", Host: u.Host, Path: "/robots.txt"}).String()
	b, robotMedia, status, e := authorHTTP(ctx, c, robots, 256<<10)
	if e != nil || status != 200 && status != 404 && status != 410 {
		return []archiveHint{{Provider: provider, Source: s.URL, Status: "error", Text: "Не удалось проверить robots.txt"}}
	}
	if status == 200 && robotMedia != "text/plain" {
		return []archiveHint{{Provider: provider, Source: s.URL, Status: "error", Text: "robots.txt не является текстовым файлом"}}
	}
	if status == 200 && !authorRobotsAllowed(string(b), u.EscapedPath()) {
		return []archiveHint{{Provider: provider, Source: s.URL, Status: "no-license", Text: "Чтение запрещено robots.txt"}}
	}
	if _, ok := c.Transport.(*http.Transport); ok {
		delay := 5 * time.Second
		if status == 200 {
			for _, line := range strings.Split(string(b), "\n") {
				k, v, ok := strings.Cut(strings.SplitN(line, "#", 2)[0], ":")
				if ok && strings.EqualFold(strings.TrimSpace(k), "crawl-delay") {
					n, e := strconv.ParseFloat(strings.TrimSpace(v), 64)
					if e == nil && n > 30 {
						return []archiveHint{{Provider: provider, Source: s.URL, Status: "no-license", Text: "Crawl-delay сайта превышает 30 секунд; проверьте вручную"}}
					}
					if e == nil && n > delay.Seconds() {
						delay = time.Duration(n * float64(time.Second))
					}
				}
			}
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return providerStatus(provider, "error")
		case <-timer.C:
		}
	}
	if _, ok := c.Transport.(*http.Transport); ok {
		if e := authorRequestWait(ctx); e != nil {
			return providerStatus(provider, "error")
		}
	}
	b, media, status, e := authorHTTP(ctx, c, s.URL, 1<<20)
	if e != nil || status != 200 {
		return []archiveHint{{Provider: provider, Source: s.URL, Status: "error", Text: "Страница недоступна или требует перенаправления"}}
	}
	return authorPageHints(b, media, s.URL, s.Author)
}
func (a *App) authorSitesLookup(ctx context.Context, in rightsLookup) []archiveHint {
	if in.Track.Author == "" {
		return providerStatus("Сайты авторов", "not-found")
	}
	rows, e := a.db.Query("SELECT id,author,url,created FROM rights_author_sites WHERE author_key=? ORDER BY id LIMIT 3", rightsKey(in.Track.Author))
	if e != nil {
		return providerStatus("Сайты авторов", "error")
	}
	sites := []authorSite{}
	for rows.Next() {
		var s authorSite
		if e = rows.Scan(&s.ID, &s.Author, &s.URL, &s.Created); e != nil {
			rows.Close()
			return providerStatus("Сайты авторов", "error")
		}
		sites = append(sites, s)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return providerStatus("Сайты авторов", "error")
	}
	if len(sites) == 0 {
		return providerStatus("Сайты авторов", "not-found")
	}
	out := []archiveHint{}
	for _, s := range sites {
		if ctx.Err() != nil {
			break
		}
		// Cache a page once per author, not once per module.
		hints := a.rightsArchiveCached("author-page:v1:"+rightsDigest(s.Author+"\x00"+s.URL), func() []archiveHint {
			if e := authorRequestWait(ctx); e != nil {
				return providerStatus("Сайты авторов", "error")
			}
			return analyzeAuthorSite(ctx, authorPageClient(), s)
		})
		out = append(out, hints...)
	}
	return out
}
func (a *App) authorSitesAPI(w http.ResponseWriter, r *http.Request) {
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
			fail(w, 409, "Отмените или завершите задание")
			return
		}
		var s authorSite
		if !readQuery(w, r, &s, 8192) {
			return
		}
		if r.Method == "POST" {
			s.Author = strings.TrimSpace(s.Author)
			s.URL = strings.TrimSpace(s.URL)
			if _, ok := authorPageURL(s.URL); !ok || len(s.Author) < 2 || len(s.Author) > 256 {
				fail(w, 400, "Укажите автора и публичную HTTPS-страницу без параметров")
				return
			}
			res, e := a.db.Exec("INSERT OR IGNORE INTO rights_author_sites(author,author_key,url,created) SELECT ?,?,?,? WHERE (SELECT count(*) FROM rights_author_sites)<10000 AND (SELECT count(*) FROM rights_author_sites WHERE author_key=?)<3", s.Author, rightsKey(s.Author), s.URL, time.Now().Unix(), rightsKey(s.Author))
			if e != nil {
				fail(w, 500, "Ошибка БД")
				return
			}
			n, e := res.RowsAffected()
			if e != nil || n != 1 {
				fail(w, 409, "Дубликат или лимит страниц")
				return
			}
		} else {
			if s.ID <= 0 {
				fail(w, 400, "Неизвестная страница")
				return
			}
			res, e := a.db.Exec("DELETE FROM rights_author_sites WHERE id=?", s.ID)
			if e != nil {
				fail(w, 500, "Ошибка БД")
				return
			}
			n, e := res.RowsAffected()
			if e != nil || n != 1 {
				fail(w, 404, "Страница не найдена")
				return
			}
		}
	}
	// Cursor pagination avoids hiding older records as the registry grows.
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	if after <= 0 {
		after = 1 << 62
	}
	rows, e := a.db.Query("SELECT id,author,url,created FROM rights_author_sites WHERE id<? ORDER BY id DESC LIMIT 101", after)
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	defer rows.Close()
	items := []authorSite{}
	for rows.Next() {
		var s authorSite
		if rows.Scan(&s.ID, &s.Author, &s.URL, &s.Created) != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		items = append(items, s)
	}
	if rows.Err() != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	next := int64(0)
	if len(items) > 100 {
		items = items[:100]
		next = items[99].ID
	}
	respond(w, map[string]any{"items": items, "next": next})
}
