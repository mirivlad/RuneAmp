package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"

	"golang.org/x/net/html"
)

// A supplied authenticated session is only sent to a validated BotB entry.
// License evidence is a manual candidate until original identity is proven.
func botbCardLicense(ctx context.Context, c *http.Client, source, cookiePath string) (string, error) {
	u, e := url.Parse(source)
	if e != nil || u.Scheme != "https" || u.Host != "battleofthebits.com" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || !strings.HasPrefix(u.Path, "/arena/Entry/") || path.Clean(u.Path) != strings.TrimSuffix(u.Path, "/") {
		return "", errors.New("некорректный адрес карточки BotB")
	}
	f, e := os.Open(cookiePath)
	if e != nil {
		return "", errors.New("не удалось открыть файл сессии BotB")
	}
	raw, e := io.ReadAll(io.LimitReader(f, 8193))
	f.Close()
	if e != nil || len(raw) > 8192 {
		return "", errors.New("не удалось прочитать файл сессии BotB")
	}
	cookie := strings.TrimSpace(string(raw))
	if cookie == "" || strings.ContainsAny(cookie, "\r\n") {
		return "", errors.New("некорректный файл сессии BotB")
	}
	req, e := http.NewRequestWithContext(ctx, "GET", source, nil)
	if e != nil {
		return "", errors.New("некорректный адрес карточки BotB")
	}
	req.Header.Set("User-Agent", "RuneAmp rights lookup (+https://github.com/mirivlad/RuneAmp)")
	req.Header.Set("Cookie", cookie)
	// Never follow redirects with credentials, even when a caller supplies a
	// client with permissive redirect handling.
	client := *c
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, e := client.Do(req)
	if e != nil {
		return "", errors.New("карточка BotB недоступна")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("карточка BotB недоступна (HTTP %d)", resp.StatusCode)
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, 2<<20+1))
	if e != nil || len(b) > 2<<20 {
		return "", errors.New("не удалось прочитать карточку BotB")
	}
	doc, e := html.Parse(strings.NewReader(string(b)))
	if e != nil {
		return "", errors.New("некорректная карточка BotB")
	}
	var links []string
	var visit func(*html.Node, bool)
	visit = func(n *html.Node, inStats bool) {
		if n.Type == html.ElementNode {
			for _, a := range n.Attr {
				if a.Key == "id" && a.Val == "entry_stats" {
					inStats = true
				}
			}
			if inStats && n.Data == "a" {
				rel, href := "", ""
				for _, a := range n.Attr {
					if a.Key == "rel" {
						rel = a.Val
					}
					if a.Key == "href" {
						href = a.Val
					}
				}
				for _, word := range strings.Fields(rel) {
					if strings.EqualFold(word, "license") {
						links = append(links, href)
						break
					}
				}
			}
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			visit(child, inStats)
		}
	}
	visit(doc, false)
	if len(links) != 1 {
		return "", errors.New("в карточке нет единственной ссылки на лицензию")
	}
	license := detectLicense(links[0])
	if license == "" || !explicitArchiveLicense(links[0], license) {
		return "", errors.New("лицензия карточки не распознана")
	}
	return license, nil
}
