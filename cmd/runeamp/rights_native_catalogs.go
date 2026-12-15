package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
)

const sndhCatalogMaxUpload = 192 << 20

// Import the original SNDH ZIP without executing or extracting any files.
// Hashes refer to the archived SNDH bytes, not a converted YM recording.
func sndhCatalogJSONL(ctx context.Context, data []byte) ([]byte, error) {
	z, e := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if e != nil {
		return nil, e
	}
	if len(z.File) > 100000 {
		return nil, errors.New("слишком много элементов SNDH ZIP")
	}
	var output bytes.Buffer
	enc := json.NewEncoder(&output)
	var total uint64
	for i, f := range z.File {
		if i%128 == 0 {
			catalogParsed(ctx, i)
		}
		if e = ctx.Err(); e != nil {
			return nil, e
		}
		if !f.Mode().IsRegular() || !validArchivePath(f.Name) {
			continue
		}
		ext := strings.ToLower(path.Ext(f.Name))
		if ext != ".sndh" && ext != ".snd" {
			continue
		}
		if f.UncompressedSize64 > 4<<20 || total+f.UncompressedSize64 > 512<<20 {
			return nil, errors.New("превышен лимит распакованных SNDH")
		}
		total += f.UncompressedSize64
		r, e := f.Open()
		if e != nil {
			return nil, e
		}
		sha, md := sha256.New(), md5.New()
		n, e := io.Copy(io.MultiWriter(sha, md), io.LimitReader(rightsContextReader{ctx: ctx, r: r}, int64(f.UncompressedSize64)+1))
		r.Close()
		if e != nil || n != int64(f.UncompressedSize64) {
			return nil, errors.New("повреждённая запись SNDH")
		}
		title := strings.ReplaceAll(strings.TrimSuffix(path.Base(f.Name), path.Ext(f.Name)), "_", " ")
		parts := strings.Split(f.Name, "/")
		author := ""
		// Archive layout is not universally artist/title. Treat parent directory
		// as a tentative attribution, not an author verified by file metadata.
		if len(parts) >= 3 {
			author = strings.ReplaceAll(parts[len(parts)-2], "_", " ")
		}
		v := rightsCatalogRecord{SHA: hex.EncodeToString(sha.Sum(nil)), MD5: hex.EncodeToString(md.Sum(nil)), Filename: path.Base(f.Name), Title: title, Author: author, Path: f.Name, URL: "https://sndh.atari.org/", Evidence: "SNDH ZIP: " + f.Name + " · имя автора из пути, требует проверки"}
		// Empty format enables tentative exact author/title cross-format
		// discovery (e.g. Atari YM); never claim bit identity for conversions.
		if e = enc.Encode(v); e != nil {
			return nil, e
		}
		if output.Len() > 64<<20 {
			return nil, errors.New("слишком большой индекс SNDH")
		}
	}
	if output.Len() == 0 {
		return nil, errors.New("нет файлов SNDH в ZIP")
	}
	return output.Bytes(), nil
}

// A saved native AMP module listing is a useful offline fallback when AMP
// blocks automated requests. Only use rows with known column headings and
// recognized module types; no module download or anti-bot circumvention.
func ampCatalogJSONL(data []byte) ([]byte, error) {
	doc, e := html.Parse(bytes.NewReader(data))
	if e != nil {
		return nil, e
	}
	var output bytes.Buffer
	enc := json.NewEncoder(&output)
	module, composer, format := -1, -1, -1
	var walk func(*html.Node, int)
	walk = func(n *html.Node, depth int) {
		if depth > 80 || output.Len() > 64<<20 {
			return
		}
		if n.Type == html.ElementNode && n.Data == "table" {
			module, composer, format = -1, -1, -1
		}
		if n.Type == html.ElementNode && n.Data == "tr" {
			cells := []*html.Node{}
			v := []string{}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				if c.Type == html.ElementNode && (c.Data == "td" || c.Data == "th") {
					cells = append(cells, c)
					v = append(v, rightsHTMLText(c))
				}
			}
			hm, hc, hf := -1, -1, -1
			for i, x := range v {
				switch rightsKey(x) {
				case "module":
					hm = i
				case "composer":
					hc = i
				case "format":
					hf = i
				}
			}
			if hm >= 0 && hc >= 0 && hf >= 0 {
				module, composer, format = hm, hc, hf
				return
			}
			if module >= 0 && composer >= 0 && format >= 0 && max(module, composer, format) < len(v) {
				f := strings.ToLower(v[format])
				if formatInfo(f).Family != "tracker" {
					return
				}
				title, author := v[module], v[composer]
				if title == "" || author == "" || len(title) > 512 || len(author) > 512 {
					return
				}
				filename := title
				if strings.HasPrefix(strings.ToLower(filename), f+".") {
					filename = filename[len(f)+1:] + "." + f
				} else if !strings.EqualFold(path.Ext(filename), "."+f) {
					filename += "." + f
				}
				src := "https://amp.dascene.net/"
				var find func(*html.Node)
				find = func(x *html.Node) {
					if x.Type == html.ElementNode && x.Data == "a" {
						raw := nodeAttr(x, "href")
						if strings.HasPrefix(raw, "/") {
							raw = "https://amp.dascene.net" + raw
						} else if !strings.Contains(raw, ":") {
							raw = "https://amp.dascene.net/" + raw
						}
						if _, id := ampReference(raw); id > 0 {
							src = raw
						}
					}
					for c := x.FirstChild; c != nil; c = c.NextSibling {
						find(c)
					}
				}
				find(cells[module])
				if src == "https://amp.dascene.net/" {
					find(cells[composer])
				}
				rec := rightsCatalogRecord{Filename: filename, Title: strings.TrimSuffix(filename, path.Ext(filename)), Author: author, Format: f, URL: src, Evidence: "AMP: " + strings.Join(v, " · ")}
				if catalogRecordValid(rec) {
					_ = enc.Encode(rec)
				}
			}
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, depth+1)
		}
	}
	walk(doc, 0)
	if output.Len() == 0 {
		return nil, errors.New("не найдены строки Module / Composer / Format")
	}
	if output.Len() > 64<<20 {
		return nil, errors.New("слишком большой индекс AMP")
	}
	return output.Bytes(), nil
}
func validRightsCatalogKind(id, kind string) bool {
	return catalogProviderName(id) != "" && (kind == "jsonl" || kind == "modland" && id == "modland" || kind == "stil" && id == "hvsc" || kind == "sndh-zip" && id == "sndh" || kind == "amp-html" && id == "amp" || kind == "demozoo-sql-gz" && id == "demozoo" || kind == "scene-list" && id == "scene" || kind == "botb-json" && id == "botb-index")
}

// Select the highest year advertised on the official download page.
// Only the full long-filename archive (not updates or ZX/CPC extras).
var sndhFullZIP = regexp.MustCompile(`^files/sndh([0-9]{4})_lf\.zip$`)

func latestSNDHZIP(data []byte) string {
	doc, e := html.Parse(bytes.NewReader(data))
	if e != nil {
		return ""
	}
	best := 0
	result := ""
	var walk func(*html.Node, int)
	walk = func(n *html.Node, depth int) {
		if depth > 80 {
			return
		}
		if n.Type == html.ElementNode && n.Data == "a" {
			m := sndhFullZIP.FindStringSubmatch(nodeAttr(n, "href"))
			if len(m) == 2 {
				year, _ := strconv.Atoi(m[1])
				if year > best {
					best = year
					result = "https://sndh.atari.org/" + m[0]
				}
			}
		}
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			walk(ch, depth+1)
		}
	}
	walk(doc, 0)
	return result
}
func downloadSNDHIndex(ctx context.Context) ([]byte, error) {
	raw := strings.TrimSpace(os.Getenv("RUNEAMP_SNDH_INDEX_URL"))
	c := authorPageClient()
	c.Timeout = 180 * time.Second
	b, media, status, e := authorHTTP(ctx, c, "https://sndh.atari.org/robots.txt", 256<<10)
	if e != nil || status != 200 && status != 404 && status != 410 {
		return nil, errors.New("не удалось проверить robots.txt")
	}
	if status == 200 && media != "text/plain" {
		return nil, errors.New("некорректный robots.txt")
	}
	robots := ""
	if status == 200 {
		robots = string(b)
	}
	delay := 5 * time.Second
	for _, line := range strings.Split(robots, "\n") {
		k, v, ok := strings.Cut(strings.SplitN(line, "#", 2)[0], ":")
		if ok && strings.EqualFold(strings.TrimSpace(k), "crawl-delay") {
			n, e := strconv.ParseFloat(strings.TrimSpace(v), 64)
			if e == nil && n > 30 {
				return nil, errors.New("crawl-delay превышает 30 секунд; используйте импорт ZIP")
			}
			if e == nil && n > delay.Seconds() {
				delay = time.Duration(n * float64(time.Second))
			}
		}
	}
	wait := func() error {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return nil
		}
	}
	if raw == "" {
		if !authorRobotsAllowed(robots, "/download.php") {
			return nil, errors.New("чтение страницы загрузок запрещено robots.txt")
		}
		if e = wait(); e != nil {
			return nil, e
		}
		page, _, code, e := authorHTTP(ctx, c, "https://sndh.atari.org/download.php", 1<<20)
		if e != nil || code != 200 {
			return nil, errors.New("страница загрузок SNDH недоступна")
		}
		raw = latestSNDHZIP(page)
		if raw == "" {
			return nil, errors.New("не найден полный ZIP SNDH; используйте ручной импорт")
		}
	}
	u, ok := sameSite(raw, "sndh.atari.org")
	if !ok || u.RawQuery != "" || !strings.EqualFold(path.Ext(u.Path), ".zip") {
		return nil, errors.New("нужен официальный HTTPS URL ZIP SNDH")
	}
	if !authorRobotsAllowed(robots, u.EscapedPath()) {
		return nil, errors.New("загрузка запрещена robots.txt")
	}
	if e = wait(); e != nil {
		return nil, e
	}
	return archiveGet(ctx, c, raw, sndhCatalogMaxUpload)
}

func botbCatalogJSONL(ctx context.Context, data []byte) ([]byte, error) {
	var entries []struct {
		Title  string
		Format string `json:"format_token"`
		Author string `json:"authors_display"`
		URL    string `json:"profile_url"`
	}
	if e := json.Unmarshal(data, &entries); e != nil {
		return nil, errors.New("ожидается массив записей официального BotB API")
	}
	if len(entries) > rightsCatalogMaxRows {
		return nil, errors.New("слишком много записей BotB")
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	for _, v := range entries {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		u, ok := sameSite(v.URL, "battleofthebits.com")
		if !ok || !strings.HasPrefix(u.Path, "/arena/Entry/") {
			continue
		}
		f := strings.ToLower(v.Format)
		family := formatInfo(f).Family
		if family != "tracker" && family != "chiptune" {
			continue
		}
		title := strings.TrimSpace(v.Title)
		author := strings.TrimSpace(v.Author)
		rec := rightsCatalogRecord{Title: strings.TrimSuffix(title, "."+f), Author: author, Format: f, URL: v.URL, Evidence: "Battle of the Bits: " + title + " — " + author}
		if strings.EqualFold(path.Ext(title), "."+f) && !strings.ContainsAny(title, "/\\") {
			rec.Filename = title
		}
		if !catalogRecordValid(rec) {
			continue
		}
		if e := enc.Encode(rec); e != nil {
			return nil, e
		}
	}
	if out.Len() == 0 {
		return nil, errors.New("BotB: нет поддерживаемых музыкальных записей")
	}
	return out.Bytes(), nil
}
