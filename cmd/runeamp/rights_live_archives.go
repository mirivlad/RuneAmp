package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

func providerStatus(name, status string) []archiveHint {
	return []archiveHint{{Provider: name, Status: status}}
}
func lookupIdentityKey(t Track) string {
	title, author, file := rightsSearchTerms(t)
	return rightsDigest(title + "\x00" + author + "\x00" + file + "\x00" + t.Format)
}
func sameSite(raw, host string) (*url.URL, bool) {
	u, e := url.Parse(raw)
	return u, e == nil && u.Scheme == "https" && strings.EqualFold(u.Host, host) && u.User == nil && u.Fragment == ""
}
func safeScenePath(p string) bool {
	return strings.HasPrefix(p, "/") && validArchivePath(p) && !strings.HasPrefix(p, "/incoming/")
}
func sceneViewURL(p string) string {
	return (&url.URL{Scheme: "https", Host: "files.scene.org", Path: "/view" + p}).String()
}
func sceneMirrorURL(p string) string {
	return (&url.URL{Scheme: "https", Host: "archive.scene.org", Path: "/pub" + p}).String()
}

type sceneFile struct {
	Filename string `json:"filename"`
	FullPath string `json:"fullPath"`
	Size     int64  `json:"size"`
}

func sceneReadmeHints(ctx context.Context, data []byte, in rightsLookup, source string) []archiveHint {
	z, e := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if e != nil || len(z.File) > 1024 {
		return nil
	}
	// Never unpack to disk; verify the exact local module before reading notes.
	verified := false
	var hashed uint64
	for _, f := range z.File {
		if !validArchivePath(f.Name) || !f.Mode().IsRegular() || f.UncompressedSize64 != uint64(in.Track.Size) || f.UncompressedSize64 > 16<<20 {
			continue
		}
		ext := strings.ToLower(strings.TrimPrefix(path.Ext(f.Name), "."))
		if ext != in.Track.Format {
			continue
		}
		if hashed+f.UncompressedSize64 > 32<<20 || ctx.Err() != nil {
			break
		}
		hashed += f.UncompressedSize64
		r, e := f.Open()
		if e != nil {
			continue
		}
		h := sha256.New()
		n, e := io.Copy(h, io.LimitReader(rightsContextReader{ctx: ctx, r: r}, int64(f.UncompressedSize64)+1))
		r.Close()
		if e == nil && n == in.Track.Size && hex.EncodeToString(h.Sum(nil)) == in.SHA {
			verified = true
			break
		}
	}
	if !verified {
		return nil
	}
	out := []archiveHint{}
	for _, f := range z.File {
		if !validArchivePath(f.Name) || !f.Mode().IsRegular() || f.UncompressedSize64 > 65536 {
			continue
		}
		base := strings.ToLower(path.Base(f.Name))
		ext := path.Ext(base)
		if !(strings.HasPrefix(base, "readme") || strings.HasPrefix(base, "license") || strings.HasPrefix(base, "copying") || ext == ".nfo" || ext == ".diz") {
			continue
		}
		r, e := f.Open()
		if e != nil {
			continue
		}
		b, e := io.ReadAll(io.LimitReader(r, 65537))
		r.Close()
		if e != nil || len(b) > 65536 {
			continue
		}
		v := strings.ToValidUTF8(string(b), "�")
		if lic := retroLicenseHint(v); lic != "" {
			out = append(out, archiveHint{Provider: "Scene.org (API)", Source: source, Status: "review", License: lic, Text: "SHA-256 модуля совпадает; " + f.Name + " · " + trimRightsText(v, 1800)})
		}
		if len(out) >= 5 {
			break
		}
	}
	return out
}
func sceneRightsLookup(ctx context.Context, c *http.Client, in rightsLookup) []archiveHint {
	const name = "Scene.org (API)"
	title, _, filename := rightsSearchTerms(in.Track)
	if len([]rune(title)) < 3 || filename == "" {
		return providerStatus(name, "not-found")
	}
	// Search exact filename or release basename. Limit downloads to small
	// relevant originals; never follow mirror links from untrusted JSON.
	q := url.Values{"q": {fmt.Sprintf("%q", filename)}}
	b, e := archiveGet(ctx, c, "https://files.scene.org/api/search/?"+q.Encode(), 2<<20)
	if e != nil {
		return []archiveHint{{Provider: name, Status: "error", Text: e.Error()}}
	}
	var res struct {
		Success bool
		Files   []sceneFile
	}
	if json.Unmarshal(b, &res) != nil || !res.Success {
		return providerStatus(name, "error")
	}
	out := []archiveHint{}
	for _, v := range res.Files {
		if !safeScenePath(v.FullPath) || !strings.EqualFold(path.Base(v.FullPath), v.Filename) || !strings.EqualFold(v.Filename, filename) {
			continue
		}
		h := archiveHint{Provider: name, Source: sceneViewURL(v.FullPath), Status: "identity", Text: "Имя файла совпадает: " + v.FullPath}
		if v.Size == in.Track.Size && v.Size > 0 && v.Size <= 16<<20 && in.SHA != "" {
			raw, e := archiveGet(ctx, c, sceneMirrorURL(v.FullPath), v.Size)
			if e == nil && int64(len(raw)) == v.Size {
				sum := sha256.Sum256(raw)
				if hex.EncodeToString(sum[:]) == in.SHA {
					h.Text = "Оригинал совпадает по SHA-256: " + v.FullPath
				} else {
					continue
				}
			}
		}
		out = append(out, h)
		if len(out) >= 3 {
			break
		}
	}
	// Linked releases identified by Demozoo are more specific than arbitrary
	// zip names. ZIP downloads are opt-in through this provider.
	seen := map[string]bool{}
	for _, h := range archiveReferences(in.Refs) {
		u, ok := sameSite(h.Source, "files.scene.org")
		if !ok || !strings.HasPrefix(u.Path, "/view/") {
			continue
		}
		p := strings.TrimPrefix(u.Path, "/view")
		if !safeScenePath(p) || !strings.EqualFold(path.Ext(p), ".zip") || seen[p] {
			continue
		}
		seen[p] = true
		if len(seen) > 2 {
			break
		}
		raw, e := archiveGet(ctx, c, sceneMirrorURL(p), 16<<20)
		if e == nil {
			out = append(out, sceneReadmeHints(ctx, raw, in, sceneViewURL(p))...)
		}
	}
	if len(out) == 0 {
		return providerStatus(name, "not-found")
	}
	return out
}

type demoLink struct {
	Class string `json:"link_class"`
	URL   string `json:"url"`
}
type demoNick struct {
	Name     string
	Releaser struct {
		ID    int64
		Name  string
		Group bool `json:"is_group"`
	}
}
type demoProduction struct {
	ID        int64
	Title     string
	Supertype string
	URL       string     `json:"demozoo_url"`
	Authors   []demoNick `json:"author_nicks"`
	Downloads []demoLink `json:"download_links"`
	Links     []demoLink `json:"external_links"`
}

func demoGet(ctx context.Context, c *http.Client, key, raw string, dst any) error {
	u, ok := sameSite(raw, "demozoo.org")
	if !ok || !strings.HasPrefix(u.Path, "/api/v1/") {
		return fmt.Errorf("invalid Demozoo URL")
	}
	req, e := http.NewRequestWithContext(ctx, "GET", raw, nil)
	if e != nil {
		return e
	}
	req.Header.Set("Authorization", "Api-Key "+key)
	req.Header.Set("User-Agent", "RuneAmp rights lookup (+https://github.com/mirivlad/RuneAmp)")
	req.Header.Set("Accept", "application/json")
	// The supplied client's no-redirect policy is retained; key never leaves Demozoo.
	resp, e := c.Do(req)
	if e != nil {
		return fmt.Errorf("Demozoo unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("Demozoo HTTP %d", resp.StatusCode)
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, (2<<20)+1))
	if e != nil || len(b) > 2<<20 {
		return fmt.Errorf("invalid Demozoo response")
	}
	return json.Unmarshal(b, dst)
}
func demoRightsLookup(ctx context.Context, c *http.Client, key string, t Track, cache ...func(string, func() []archiveHint) []archiveHint) []archiveHint {
	const name = "Demozoo (API)"
	title, author, _ := rightsSearchTerms(t)
	if len([]rune(title)) < 3 {
		return providerStatus(name, "not-found")
	}
	q := url.Values{"title": {title}, "supertype": {"music"}}
	var res struct {
		Results []demoProduction
		Count   int
	}
	if e := demoGet(ctx, c, key, "https://demozoo.org/api/v1/productions/?"+q.Encode(), &res); e != nil || res.Results == nil {
		return providerStatus(name, "error")
	}
	out := []archiveHint{}
	n := 0
	authors := map[int64]string{}
	for _, v := range res.Results {
		if v.ID <= 0 || v.Supertype != "music" || rightsKey(v.Title) != rightsKey(title) {
			continue
		}
		names := []string{}
		matched := author == ""
		for _, a := range v.Authors {
			names = append(names, a.Name)
			if author != "" && (rightsKey(a.Name) == rightsKey(author) || rightsKey(a.Releaser.Name) == rightsKey(author)) {
				matched = true
				if a.Releaser.ID > 0 && !a.Releaser.Group {
					authors[a.Releaser.ID] = a.Name
				}
			}
		}
		if !matched {
			continue
		}
		n++
		if n > 2 {
			break
		}
		src := "https://demozoo.org/music/" + strconv.FormatInt(v.ID, 10) + "/"
		out = append(out, archiveHint{Provider: name, Source: src, Author: strings.Join(names, ", "), Status: "identity", Text: "Название и автор: " + v.Title + " · " + strings.Join(names, ", ")})
		var detail demoProduction
		if e := demoGet(ctx, c, key, "https://demozoo.org/api/v1/productions/"+strconv.FormatInt(v.ID, 10)+"/", &detail); e != nil {
			out = append(out, archiveHint{Provider: name, Source: src, Status: "error"})
			continue
		}
		if detail.ID != v.ID {
			continue
		}
		for _, link := range append(detail.Links, detail.Downloads...) {
			if !validRightsURL(link.URL) {
				continue
			}
			u, e := url.Parse(link.URL)
			if e != nil {
				continue
			}
			switch u.Host {
			case "files.scene.org", "csdb.dk", "amp.dascene.net", "sndh.atari.org":
				out = append(out, archiveHint{Provider: name, Source: link.URL, Status: "identity", Text: "Связанный оригинальный релиз: " + v.Title, Author: strings.Join(names, ", ")})
			}
			if len(out) >= 12 {
				break
			}
		}
	}
	// Releaser profile links are suggestions for administrator-approved pages.
	// Do not crawl arbitrary domains returned by an untrusted catalog.
	if len(authors) == 1 {
		for id, nick := range authors {
			fetch := func() []archiveHint {
				var profile struct {
					ID    int64
					Links []demoLink `json:"external_links"`
				}
				if e := demoGet(ctx, c, key, "https://demozoo.org/api/v1/releasers/"+strconv.FormatInt(id, 10)+"/", &profile); e != nil || profile.ID != id {
					return providerStatus(name, "error")
				}
				found := []archiveHint{}
				for _, l := range profile.Links {
					if !validRightsURL(l.URL) {
						continue
					}
					text := "Ссылка из профиля автора; подтвердите принадлежность перед анализом сайта"
					if u, e := url.Parse(l.URL); e == nil {
						switch u.Host {
						case "amp.dascene.net", "csdb.dk", "sndh.atari.org", "files.scene.org", "demozoo.org":
							text = "Ссылка на архив из профиля автора"
						}
					}
					found = append(found, archiveHint{Provider: name, Source: l.URL, Status: "identity", Text: text})
					if len(found) >= 5 {
						break
					}
				}
				if len(found) == 0 {
					return providerStatus(name, "not-found")
				}
				return found
			}
			var hints []archiveHint
			if len(cache) > 0 {
				hints = cache[0]("demozoo-profile:v1:"+strconv.FormatInt(id, 10), fetch)
			} else {
				hints = fetch()
			}
			for _, h := range hints {
				if h.Status == "identity" {
					h.Author = nick
					out = append(out, h)
				}
			}
		}
	}

	if len(out) == 0 {
		return providerStatus(name, "not-found")
	}
	return out
}

var fixedArchiveRefRE = regexp.MustCompile(`https://(?:csdb\.dk|amp\.dascene\.net|files\.scene\.org)/[^\s<>"']+`)

func archiveReferences(hints []archiveHint) []archiveHint {
	out := append([]archiveHint(nil), hints...)
	for _, h := range hints {
		for _, u := range fixedArchiveRefRE.FindAllString(h.Text, 4) {
			u = strings.TrimRight(u, ".,);]")
			out = append(out, archiveHint{Source: u, Author: h.Author})
		}
	}
	return out
}
func csdbReference(raw string) (string, int64) {
	u, ok := sameSite(raw, "csdb.dk")
	if !ok {
		return "", 0
	}
	kind := strings.TrimSuffix(strings.Trim(u.Path, "/"), "/index.php")
	if kind != "sid" && kind != "release" {
		return "", 0
	}
	n, e := strconv.ParseInt(u.Query().Get("id"), 10, 64)
	if e != nil || n <= 0 {
		return "", 0
	}
	return kind, n
}
func csdbRightsLookup(ctx context.Context, c *http.Client, in rightsLookup) []archiveHint {
	const name = "CSDb (XML)"
	refs := map[string]bool{}
	out := []archiveHint{}
	for _, h := range archiveReferences(in.Refs) {
		kind, id := csdbReference(h.Source)
		if id == 0 {
			continue
		}
		key := kind + ":" + strconv.FormatInt(id, 10)
		if refs[key] {
			continue
		}
		refs[key] = true
		if len(refs) > 3 {
			break
		}
		q := url.Values{"type": {kind}, "id": {strconv.FormatInt(id, 10)}, "depth": {"1"}}
		b, e := archiveGet(ctx, c, "https://csdb.dk/webservice/?"+q.Encode(), 2<<20)
		if e != nil {
			return append(out, archiveHint{Provider: name, Source: h.Source, Status: "error", Text: e.Error()})
		}
		var doc struct {
			XMLName xml.Name
			SID     struct {
				ID       int64  `xml:"ID"`
				Name     string `xml:"Name"`
				HVSCPath string `xml:"HVSCPath"`
			} `xml:"SID"`
			Release struct {
				ID   int64  `xml:"ID"`
				Name string `xml:"Name"`
			} `xml:"Release"`
		}
		if xml.Unmarshal(b, &doc) != nil {
			return append(out, archiveHint{Provider: name, Status: "error"})
		}
		nameValue := ""
		if kind == "sid" && doc.SID.ID == id {
			nameValue = doc.SID.Name
			if doc.SID.HVSCPath != "" {
				nameValue += " · " + doc.SID.HVSCPath
			}
		} else if kind == "release" && doc.Release.ID == id {
			nameValue = doc.Release.Name
		}
		if nameValue == "" {
			continue
		}
		out = append(out, archiveHint{Provider: name, Source: h.Source, Status: "identity", Text: trimRightsText(nameValue, 1000)})
	}
	if len(out) == 0 {
		return providerStatus(name, "not-found")
	}
	return out
}

func ampReference(raw string) (string, int64) {
	u, ok := sameSite(raw, "amp.dascene.net")
	if !ok {
		return "", 0
	}
	var kind, s string
	p := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(p) == 2 && (p[0] == "composer" || p[0] == "module") {
		kind, s = p[0], p[1]
	} else if u.Path == "/detail.php" {
		kind, s = "composer", u.Query().Get("view")
	} else if u.Path == "/downmod.php" || u.Path == "/analyzer2.php" {
		kind, s = "module", u.Query().Get("index")
		if s == "" {
			s = u.Query().Get("idx")
		}
	}
	n, e := strconv.ParseInt(s, 10, 64)
	if e != nil || n <= 0 {
		return "", 0
	}
	return kind, n
}
func ampRightsLookup(ctx context.Context, c *http.Client, in rightsLookup) []archiveHint {
	const name = "AMP (карточки)"
	title, author, filename := rightsSearchTerms(in.Track)
	if formatInfo(in.Track.Format).Family != "tracker" {
		return providerStatus(name, "not-found")
	}
	out := []archiveHint{}
	seen := map[string]bool{}
	for _, h := range archiveReferences(in.Refs) {
		kind, id := ampReference(h.Source)
		if id == 0 {
			continue
		}
		if kind == "composer" && (author == "" || rightsKey(h.Author) != rightsKey(author)) {
			continue
		}
		key := kind + ":" + strconv.FormatInt(id, 10)
		if seen[key] {
			continue
		}
		seen[key] = true
		if len(seen) > 2 {
			break
		}
		src := "https://amp.dascene.net/" + kind + "/" + strconv.FormatInt(id, 10)
		b, e := archiveGet(ctx, c, src, 1<<20)
		if e != nil {
			return append(out, archiveHint{Provider: name, Source: src, Status: "error", Text: e.Error()})
		}
		doc, e := html.Parse(bytes.NewReader(b))
		if e != nil {
			return append(out, archiveHint{Provider: name, Source: src, Status: "error"})
		}
		// Do not infer a grant from archive-wide copyright notices. Match a
		// module row by exact displayed title/filename (or module card).
		var visit func(*html.Node)
		visit = func(n *html.Node) {
			if len(out) >= 5 {
				return
			}
			if n.Type == html.ElementNode && n.Data == "tr" {
				cells := []string{}
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					if c.Type == html.ElementNode && c.Data == "td" {
						cells = append(cells, rightsHTMLText(c))
					}
				}
				if len(cells) >= 3 {
					for _, v := range cells {
						if rightsKey(v) == rightsKey(title) || rightsKey(v) == rightsKey(filename) || rightsKey(v) == rightsKey(in.Track.Format+"."+title) {
							out = append(out, archiveHint{Provider: name, Source: src, Status: "identity", Text: trimRightsText(strings.Join(cells, " · "), 1000)})
							break
						}
					}
				}
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				visit(c)
			}
		}
		visit(doc)
		if kind == "module" && len(out) == 0 {
			out = append(out, archiveHint{Provider: name, Source: src, Status: "identity", Text: "Карточка модуля по ссылке из каталога, требуется проверка"})
		}
	}
	if len(out) == 0 {
		return providerStatus(name, "not-found")
	}
	return out
}

func (a *App) directRightsProviders(c *http.Client) []rightsProvider {
	key := os.Getenv("RUNEAMP_DEMOZOO_API_KEY")
	out := []rightsProvider{
		{ID: "demozoo-api", Name: "Demozoo (API)", Enabled: key != "", Available: key != "", Lookup: func(ctx context.Context, in rightsLookup) []archiveHint {
			return a.rightsArchiveCached("demozoo-api:v1:"+lookupIdentityKey(in.Track), func() []archiveHint { return demoRightsLookup(ctx, c, key, in.Track, a.rightsArchiveCached) })
		}},
		{ID: "scene-api", Name: "Scene.org (API)", Available: true, Lookup: func(ctx context.Context, in rightsLookup) []archiveHint {
			return a.rightsArchiveCached("scene-api:v1:"+in.SHA+":"+lookupIdentityKey(in.Track)+":"+referenceDigest(in.Refs), func() []archiveHint { return sceneRightsLookup(ctx, c, in) })
		}},
		{ID: "csdb-api", Name: "CSDb (XML)", Available: true, Lookup: func(ctx context.Context, in rightsLookup) []archiveHint {
			return a.rightsArchiveCached("csdb-api:v1:"+referenceDigest(in.Refs), func() []archiveHint { return csdbRightsLookup(ctx, c, in) })
		}},
		{ID: "amp-api", Name: "AMP (карточки)", Available: true, Lookup: func(ctx context.Context, in rightsLookup) []archiveHint {
			return a.rightsArchiveCached("amp-api:v1:"+lookupIdentityKey(in.Track)+":"+referenceDigest(in.Refs), func() []archiveHint { return ampRightsLookup(ctx, c, in) })
		}},
	}
	return out
}
func referenceDigest(hints []archiveHint) string {
	v := []string{}
	for _, h := range archiveReferences(hints) {
		if h.Source != "" {
			v = append(v, h.Source)
		}
	}
	return rightsDigest(strings.Join(v, "\x00"))
}
