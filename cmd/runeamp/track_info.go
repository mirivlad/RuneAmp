package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

type trackInfoSource struct {
	Provider string `json:"provider"`
	URL      string `json:"url,omitempty"`
	Method   string `json:"method"`
	License  string `json:"license,omitempty"`
	Status   string `json:"status"`
	Text     string `json:"text,omitempty"`
}
type trackInfoView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Metadata
	Format   string            `json:"format"`
	Size     int64             `json:"size"`
	Songs    int               `json:"songs,omitempty"`
	Song     int               `json:"song,omitempty"`
	License  string            `json:"license"`
	Credit   string            `json:"credit,omitempty"`
	Evidence string            `json:"evidence,omitempty"`
	State    string            `json:"state"`
	Updated  int64             `json:"updated,omitempty"`
	Sources  []trackInfoSource `json:"sources"`
}

// Only known public archives are linked for non-admin audiences. Never
// return arbitrary imported evidence, local filenames, URL credentials or
// arbitrary query strings. This is a link, not an outbound server request.
func publicTrackSource(raw string) string {
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || u.Opaque != "" || u.Fragment != "" {
		return ""
	}
	switch u.Host {
	case "zxart.ee", "modland.com", "ftp.modland.com", "hvsc.de", "www.hvsc.c64.org", "demozoo.org", "files.scene.org", "scene.org", "battleofthebits.com", "csdb.dk", "amp.dascene.net", "sndh.atari.org":
		if u.RawQuery != "" {
			return ""
		}
	case "modarchive.org":
		q := u.Query()
		if u.Path != "/index.php" || len(q) != 2 || q.Get("request") != "view_by_moduleid" || len(q["query"]) != 1 || len(q["request"]) != 1 {
			return ""
		}
		id := q.Get("query")
		if id == "" || len(id) > 15 {
			return ""
		}
		for _, c := range id {
			if c < '0' || c > '9' {
				return ""
			}
		}
		return "https://modarchive.org/index.php?request=view_by_moduleid&query=" + id
	default:
		return ""
	}
	return u.String()
}
func publicTrackProvider(raw string) string {
	u, _ := url.Parse(raw)
	if u == nil {
		return ""
	}
	switch u.Host {
	case "zxart.ee":
		return "ZX-Art"
	case "modland.com", "ftp.modland.com":
		return "ModLand"
	case "hvsc.de", "www.hvsc.c64.org":
		return "HVSC"
	case "demozoo.org":
		return "Demozoo"
	case "files.scene.org", "scene.org":
		return "Scene.org"
	case "battleofthebits.com":
		return "Battle of the Bits"
	case "csdb.dk":
		return "CSDb"
	case "amp.dascene.net":
		return "AMP"
	case "sndh.atari.org":
		return "SNDH"
	case "modarchive.org":
		return "Mod Archive"
	}
	return ""
}
func trackSourceMethod(h archiveHint) string {
	if h.TrustedManifest > 0 {
		return "SHA-256 · подтверждённый администратором набор"
	}
	if h.Exact {
		return "SHA-256 · подтверждён оригинал"
	}
	for _, m := range []string{"По SHA-256", "По MD5", "По пути HVSC", "По метаданным"} {
		if strings.HasPrefix(h.Text, m+" ·") || h.Text == m {
			return m
		}
	}
	return "Сведения источника · требуют проверки"
}
func (a *App) trackInfo(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	t, f, e := a.get(r.PathValue("id"))
	if e != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	if !a.mayServe(r, t, f) {
		http.NotFound(w, r)
		return
	}
	admin := a.isRightsAdmin(r)
	base, _, ok := splitSongID(t.ID)
	if !ok {
		http.NotFound(w, r)
		return
	}
	meta := []Track{t}
	meta[0].ID = base
	if e = a.applyMetadata(meta); e != nil {
		fail(w, 500, "Ошибка метаданных")
		return
	}
	if a.simpleAccessOnly {
		respond(w, struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			Metadata
			Format string `json:"format"`
			Size   int64  `json:"size"`
			Songs  int    `json:"songs,omitempty"`
			Song   int    `json:"song,omitempty"`
		}{t.ID, t.Name, meta[0].Metadata, t.Format, t.Size, t.Songs, t.Song})
		return
	}
	v := trackInfoView{ID: t.ID, Name: t.Name, Metadata: meta[0].Metadata, Format: t.Format, Size: t.Size, Songs: t.Songs, Song: t.Song, License: "unknown", State: "unchecked", Sources: []trackInfoSource{}}
	if !a.rightsEnabled {
		respond(w, v)
		return
	}
	var right publicationRight
	e = a.db.QueryRowContext(r.Context(), "SELECT license,credit,evidence,sha256 FROM publication_rights WHERE track_id=?", base).Scan(&right.License, &right.Credit, &right.Evidence, &right.Hash)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		fail(w, 500, "Ошибка прав")
		return
	}
	var raw, hash string
	e = a.db.QueryRowContext(r.Context(), "SELECT result,hash FROM rights_search_results WHERE track_id=?", base).Scan(&raw, &hash)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		fail(w, 500, "Ошибка происхождения")
		return
	}
	var historyHash, historyRaw string
	e = a.db.QueryRowContext(r.Context(), "SELECT hash,sources FROM rights_track_provenance WHERE track_id=?", base).Scan(&historyHash, &historyRaw)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		fail(w, 500, "Ошибка истории происхождения")
		return
	}
	// Do not show evidence from a replaced file. No live network search.
	current := ""
	if right.Hash != "" || hash != "" || historyHash != "" {
		current, e = hashOpenFile(f)
		if e != nil {
			fail(w, 500, "Не удалось проверить файл")
			return
		}
	}
	if right.License != "" && (right.Hash != "" && right.Hash == current || right.License == "unknown") {
		v.License = right.License
		v.Credit = right.Credit
		if admin {
			v.Evidence = right.Evidence
		}
		if right.License != "unknown" {
			v.State = "licensed"
		}
	}
	seen := map[string]bool{}
	add := func(s trackInfoSource) {
		if len(v.Sources) >= 60 {
			return
		}
		k := s.Provider + "\x00" + s.URL + "\x00" + s.Method + "\x00" + s.License + "\x00" + s.Status
		if !seen[k] {
			seen[k] = true
			v.Sources = append(v.Sources, s)
		}
	}
	if hash != "" && hash == current {
		var res rightsSearchResult
		if json.Unmarshal([]byte(raw), &res) == nil {
			v.Updated = res.Updated
			if v.State != "licensed" {
				v.State = res.State
			}
			for _, h := range res.External {
				if h.TrustedManifest > 0 {
					var active int
					if e = a.db.QueryRowContext(r.Context(), "SELECT count(*) FROM rights_trusted_manifests WHERE id=? AND revoked=0", h.TrustedManifest).Scan(&active); e != nil {
						fail(w, 500, "Ошибка реестра доверия")
						return
					}
					if active == 0 {
						h.Status = "review"
						h.Exact = false
						h.License = ""
						h.Text = "Доверенное разрешение отозвано"
						if v.State != "licensed" {
							v.State = "review"
						}
					}
				}

				switch h.Status {
				case "identity", "candidate", "review", "archive-only", "no-license", "search-hit":
				default:
					continue
				}
				if v.State == "missing" && (h.Status == "identity" || h.Status == "no-license") {
					v.State = "identified"
				}
				src := publicTrackSource(h.Source)
				// Public projection never exposes arbitrary imported names or text.
				if !admin && src == "" {
					continue
				}
				if !admin && h.Status == "search-hit" {
					continue
				}
				s := trackInfoSource{Provider: trimRightsText(h.Provider, 100), URL: src, Method: trackSourceMethod(h), Status: h.Status}
				if !admin {
					s.Provider = publicTrackProvider(src)
				}
				if admin {
					s.Text = h.Text
					if validRightsURL(h.Source) {
						s.URL = h.Source
					}
				}
				if validLicense(h.License) {
					s.License = h.License
				}
				add(s)
			}
			if admin {
				for _, h := range res.Local {
					add(trackInfoSource{Provider: "Локальная декларация", Method: "Текст файла / сопроводительного документа", Status: "review", License: h.License, Text: h.Source + " — " + h.Text})
				}
			}
		}
	}
	if historyHash != "" && historyHash == current {
		var historical []trackProvenance
		if json.Unmarshal([]byte(historyRaw), &historical) == nil {
			for _, h := range historical {
				src := publicTrackSource(h.Source)
				if !admin && src == "" {
					continue
				}
				name := publicTrackProvider(src)
				if admin {
					name = h.Provider
					if validRightsURL(h.Source) {
						src = h.Source
					}
				}
				duplicate := false
				for _, existing := range v.Sources {
					if existing.URL == src && existing.Provider == name && existing.Method == h.Method {
						duplicate = true
						break
					}
				}
				if !duplicate {
					add(trackInfoSource{Provider: name, URL: src, Method: h.Method, Status: "previous-identity"})
				}
				if v.State == "missing" || v.State == "unchecked" {
					v.State = "identified"
				}
			}
		}
	}
	for _, m := range meta[0].MetadataOrigins {
		src := publicTrackSource(m.URL)
		if src == "" {
			continue
		}
		method := "Метаданные ZX-Art · сопоставление"
		// Metadata match is not current-file verification.
		if m.Method == "sha256" {
			method = "Метаданные ZX-Art · ранее проверен SHA-256"
		}
		add(trackInfoSource{Provider: "ZX-Art", URL: src, Method: method, Status: "identity"})
		if v.State == "unchecked" || v.State == "missing" {
			v.State = "identified"
		}
	}
	respond(w, v)
}
