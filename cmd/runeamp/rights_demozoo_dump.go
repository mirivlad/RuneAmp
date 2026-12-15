package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
)

const demozooDumpURL = "https://data.demozoo.org/demozoo-export.sql.gz"
const demozooDumpMax = 512 << 20
const demozooPlainMax = int64(4) << 30

// PostgreSQL text COPY escaping, not SQL interpretation. Only the public
// music metadata tables/columns below are read; auth, sessions, contacts,
// private notes and other unrelated records are never copied into RuneAmp.
func pgCopyValue(s string) string {
	if s == `\N` {
		return ""
	}
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		switch s[i] {
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case 'b':
			b.WriteByte('\b')
		case 'f':
			b.WriteByte('\f')
		case 'v':
			b.WriteByte('\v')
		default:
			b.WriteByte(s[i])
		}
	}
	return strings.ToValidUTF8(b.String(), "�")
}

var demoCopyHeader = regexp.MustCompile(`^COPY public\.([a-z0-9_]+) \(([^)]+)\) FROM stdin;$`)

type demoDumpNick struct {
	author int64
	name   string
}
type demoDumpWork struct {
	title   string
	authors []int64
	links   []string
}

func demoDumpLink(kind, param string) string {
	id, e := strconv.ParseInt(param, 10, 64)
	numeric := e == nil && id > 0
	switch kind {
	case "SceneOrgFile":
		if safeScenePath(param) {
			return sceneViewURL(param)
		}
	case "ModlandFile":
		if validArchivePath(param) {
			p := "/" + strings.TrimPrefix(param, "/")
			if !strings.HasPrefix(p, "/pub/modules/") {
				return ""
			}
			return (&url.URL{Scheme: "https", Host: "ftp.modland.com", Path: p}).String()
		}
	case "CsdbMusic":
		if numeric {
			return "https://csdb.dk/sid/?id=" + param
		}
	case "CsdbRelease":
		if numeric {
			return "https://csdb.dk/release/?id=" + param
		}
	case "AmpModule":
		if numeric {
			return "https://amp.dascene.net/module/" + param
		}
	case "AmpAuthor":
		if numeric {
			return "https://amp.dascene.net/composer/" + param
		}
	case "ModarchiveModule":
		if numeric {
			return "https://modarchive.org/index.php?request=view_by_moduleid&query=" + param
		}
	case "BaseUrl":
		if validRightsURL(param) {
			return param
		}
	}
	return ""
}
func demoAppendUnique[T comparable](v []T, x T, limit int) []T {
	if len(v) >= limit {
		return v
	}
	for _, a := range v {
		if a == x {
			return v
		}
	}
	return append(v, x)
}
func demozooCatalogJSONL(ctx context.Context, r io.Reader) ([]byte, error) {
	gz, e := gzip.NewReader(r)
	if e != nil {
		return nil, errors.New("ожидается gzip-дамп Demozoo")
	}
	defer gz.Close()
	lr := &io.LimitedReader{R: gz, N: demozooPlainMax + 1}
	scan := bufio.NewScanner(lr)
	scan.Buffer(make([]byte, 64<<10), 16<<20)
	tables := map[string][]string{
		"demoscene_nick":                      {"id", "releaser_id", "name"},
		"demoscene_releaserexternallink":      {"link_class", "parameter", "releaser_id"},
		"productions_production":              {"id", "title", "supertype"},
		"productions_production_author_nicks": {"production_id", "nick_id"},
		"productions_credit":                  {"production_id", "nick_id", "category"},
		"productions_productionlink":          {"link_class", "parameter", "production_id"},
	}
	seen := map[string]bool{}
	nicks := map[int64]demoDumpNick{}
	works := map[int64]*demoDumpWork{}
	sites := map[int64][]string{}
	// Credits precede productions in pg_dump's alphabetical COPY order.
	credits := map[int64][]int64{}
	var current string
	var cols map[string]int
	fieldCount := 0
	inCopy := false
	complete := false
	line := 0
	for scan.Scan() {
		line++
		if line%4096 == 0 {
			catalogParsed(ctx, line)
		}
		if line%4096 == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		s := strings.TrimSuffix(scan.Text(), "\r")
		if !inCopy {
			if strings.HasPrefix(s, "-- PostgreSQL database dump complete") {
				complete = true
			}
			if !strings.HasPrefix(s, "COPY ") {
				continue
			}
			inCopy = true
			current = ""
			m := demoCopyHeader.FindStringSubmatch(s)
			if len(m) != 3 {
				continue
			}
			required, ok := tables[m[1]]
			if !ok {
				continue
			}
			current = m[1]
			if seen[current] {
				return nil, fmt.Errorf("повтор таблицы %s", current)
			}
			seen[current] = true
			cols = map[string]int{}
			names := strings.Split(m[2], ", ")
			fieldCount = len(names)
			for i, n := range names {
				cols[strings.Trim(n, `"`)] = i
			}
			for _, n := range required {
				if _, ok := cols[n]; !ok {
					return nil, fmt.Errorf("Demozoo: в %s нет поля %s", current, n)
				}
			}
			continue
		}
		if s == `\.` {
			inCopy = false
			current = ""
			continue
		}
		if current == "" {
			continue
		}
		f := strings.Split(s, "\t")
		if len(f) != fieldCount {
			return nil, fmt.Errorf("Demozoo: неверная строка %d таблицы %s", line, current)
		}
		get := func(k string) string { return pgCopyValue(f[cols[k]]) }
		num := func(k string) int64 { v, _ := strconv.ParseInt(f[cols[k]], 10, 64); return v }
		switch current {
		case "demoscene_nick":
			id, author, name := num("id"), num("releaser_id"), get("name")
			if id > 0 && author > 0 && name != "" && len(name) <= 512 {
				nicks[id] = demoDumpNick{author, name}
			}
		case "demoscene_releaserexternallink":
			id := num("releaser_id")
			kind := get("link_class")
			if id > 0 && (kind == "BaseUrl" || kind == "AmpAuthor") {
				if v := demoDumpLink(kind, get("parameter")); v != "" && len(v) <= 512 {
					sites[id] = demoAppendUnique(sites[id], v, 3)
				}
			}
		case "productions_production":
			if get("supertype") == "music" {
				id, title := num("id"), get("title")
				if id > 0 && title != "" && len(title) <= 512 {
					works[id] = &demoDumpWork{title: title}
				}
			}
		case "productions_credit":
			if strings.EqualFold(get("category"), "Music") {
				id, nick := num("production_id"), num("nick_id")
				if id > 0 && nick > 0 {
					credits[id] = demoAppendUnique(credits[id], nick, 8)
				}
			}
		case "productions_production_author_nicks":
			if w := works[num("production_id")]; w != nil {
				if nick := num("nick_id"); nick > 0 {
					w.authors = demoAppendUnique(w.authors, nick, 8)
				}
			}
		case "productions_productionlink":
			if w := works[num("production_id")]; w != nil {
				if u := demoDumpLink(get("link_class"), get("parameter")); u != "" && len(u) <= 512 {
					w.links = demoAppendUnique(w.links, u, 5)
				}
			}
		}
		if len(nicks) > 500000 || len(works) > 500000 || len(sites) > 500000 || len(credits) > 500000 {
			return nil, errors.New("Demozoo: превышен лимит объектов")
		}
	}
	if e = scan.Err(); e != nil {
		return nil, e
	}
	if lr.N <= 0 {
		return nil, errors.New("Demozoo: превышен лимит распакованного дампа")
	}
	if inCopy || !complete {
		return nil, errors.New("Demozoo: неполный SQL-дамп")
	}
	for _, t := range []string{"demoscene_nick", "productions_production", "productions_production_author_nicks", "productions_productionlink"} {
		if !seen[t] {
			return nil, fmt.Errorf("Demozoo: отсутствует таблица %s", t)
		}
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	for id, w := range works {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		authors := w.authors
		for _, n := range credits[id] {
			authors = demoAppendUnique(authors, n, 8)
		}
		if len(authors) == 0 {
			authors = []int64{0}
		}
		// Only actual file extensions become filename leads; archive ZIP names
		// are not asserted to identify the contained music.
		filename, format := "", ""
		for _, raw := range w.links {
			u, e := url.Parse(raw)
			if e != nil {
				continue
			}
			base := path.Base(u.Path)
			ext := strings.ToLower(strings.TrimPrefix(path.Ext(base), "."))
			family := formatInfo(ext).Family
			if len(base) <= 512 && (family == "tracker" || family == "chiptune") {
				filename, format = base, ext
				break
			}
		}
		for _, n := range authors {
			nick := nicks[n]
			evidence := "Demozoo: " + w.title
			for _, u := range w.links {
				if len(evidence)+len(u) < 1100 {
					evidence += "\n" + u
				}
			}
			for _, u := range sites[nick.author] {
				if len(evidence)+len(u) < 1200 {
					if _, ok := sameSite(u, "amp.dascene.net"); ok {
						evidence += "\n" + u
					} else if _, ok := authorPageURL(u); ok {
						evidence += "\nСайт автора: " + u
					}
				}
			}
			v := rightsCatalogRecord{Title: w.title, Author: nick.name, Filename: filename, Format: format, URL: "https://demozoo.org/music/" + strconv.FormatInt(id, 10) + "/", Evidence: evidence}
			if !catalogRecordValid(v) {
				continue
			}
			if e = enc.Encode(v); e != nil {
				return nil, e
			}
			if out.Len() > rightsCatalogMaxPlain {
				return nil, errors.New("Demozoo: индекс слишком большой")
			}
		}
	}
	if out.Len() == 0 {
		return nil, errors.New("Demozoo: музыкальные записи не найдены")
	}
	return out.Bytes(), nil
}
