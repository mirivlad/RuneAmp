package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Metadata struct {
	licenseTags *[]embeddedLicenseTag // only set during explicit rights inspection; never persisted
	Title       string                `json:"title,omitempty"`
	Author      string                `json:"author,omitempty"`
	Group       string                `json:"group,omitempty"`
	Year        string                `json:"year,omitempty"`
	Platform    string                `json:"platform,omitempty"`
	Chip        string                `json:"chip,omitempty"`
}

func metadataText(b []byte) string {
	if n := bytes.IndexByte(b, 0); n >= 0 {
		b = b[:n]
	}
	if !utf8.Valid(b) {
		return ""
	}
	s := strings.TrimSpace(string(b))
	for _, r := range s {
		if unicode.IsControl(r) {
			return ""
		}
	}
	return s
}

// Read only documented, bounded header fields. Unknown or invalid values stay empty.
func extractMetadata(t Track, root *os.Root, name string) Track {
	switch t.Format {
	case "pt1", "pt2", "pt3", "ts", "stp", "asc", "as0", "psc", "sqt", "stc":
		t.Platform = "ZX Spectrum"
		t.Chip = "AY/YM"
	}
	switch t.Format {
	case "pt3", "ts", "xm", "it", "nsf", "spc", "pt1", "pt2", "stc", "psc", "s3m", "mod", "m15", "nst", "stk", "asc", "as0", "stp", "mtm", "stm", "mp3", "aac", "flac", "ogg", "opus", "m4a", "wav", "ym", "vtx", "vgm", "vgz", "gbs", "sid", "ay":
	default:
		return t
	}
	f, e := root.Open(name)
	if e != nil {
		return t
	}
	defer f.Close()
	if t.Mode == "gme" || t.Mode == "sid" {
		t = extractSongs(t, f)
	}
	switch t.Format {
	case "mp3", "aac":
		extractID3(f, t.Size, &t.Metadata)
		return t
	case "flac":
		extractFLAC(f, t.Size, &t.Metadata)
		return t
	case "ogg", "opus":
		extractOgg(f, t.Size, &t.Metadata)
		return t
	case "m4a":
		extractMP4(f, t.Size, &t.Metadata)
		return t
	case "wav":
		extractRIFF(f, t.Size, &t.Metadata)
		return t
	case "ym", "vtx":
		extractRegisters(f, t.Size, t.Format, &t.Metadata)
		return t
	case "vgm":
		extractVGM(f, t.Size, &t.Metadata)
		return t
	case "vgz":
		extractVGZ(f, &t.Metadata)
		return t
	case "mod", "m15", "nst", "stk":
		extractMOD(f, t.Size, &t.Metadata)
		return t
	case "asc", "as0":
		extractASC(f, t.Size, t.Format, &t.Metadata)
		return t
	case "stp":
		extractSTP(f, t.Size, &t.Metadata)
		return t
	}
	b := make([]byte, 256)
	n, _ := io.ReadFull(f, b)
	b = b[:n]
	switch {
	case (t.Format == "pt3" || t.Format == "ts") && len(b) >= 203 &&
		(bytes.HasPrefix(b, []byte("ProTracker 3.")) || bytes.HasPrefix(b, []byte("Vortex Tracker"))) && bytes.EqualFold(b[62:66], []byte(" by ")):
		t.Title = legacyTag(b[30:62])
		t.Author = legacyTag(b[66:98])
	case t.Format == "pt1" && len(b) >= 99 && b[0] > 0 && b[1] > 0 && b[2] < b[1]:
		t.Title = legacyTag(b[69:99])
	case t.Format == "pt2" && len(b) >= 131 && b[0] > 0 && b[1] > 0 && b[2] < b[1]:
		t.Title = legacyTag(b[101:131])
	case t.Format == "stc" && len(b) >= 27 && b[0] > 0:
		t.Title = legacyTag(b[7:25])
	case t.Format == "psc" && len(b) >= 140 && bytes.HasPrefix(b, []byte("PSC")):
		t.Title = legacyTag(b[:69])
	case t.Format == "s3m" && len(b) >= 48 && string(b[44:48]) == "SCRM":
		t.Title = legacyTag(b[:28])
	case t.Format == "mtm" && len(b) >= 24 && string(b[:3]) == "MTM":
		t.Title = legacyTag(b[4:24])
	case t.Format == "stm" && len(b) >= 29 && (string(b[20:28]) == "!Scream!" || string(b[20:28]) == "BMOD2STM"):
		t.Title = legacyTag(b[:20])
	case t.Format == "xm" && len(b) >= 60 && bytes.HasPrefix(b, []byte("Extended Module: ")) && b[37] == 0x1a:
		t.Title = legacyTag(b[17:37])
	case t.Format == "it" && len(b) >= 30 && bytes.HasPrefix(b, []byte("IMPM")):
		t.Title = legacyTag(b[4:30])
	case t.Format == "gbs" && len(b) >= 112 && string(b[:3]) == "GBS" && b[3] == 1:
		t.Title = legacyTag(b[16:48])
		t.Author = legacyTag(b[48:80])
		t.Platform = "Game Boy"
		t.Chip = "Game Boy APU"
	case t.Format == "nsf" && len(b) >= 128 && bytes.HasPrefix(b, []byte("NESM\x1a")):
		t.Title = legacyTag(b[14:46])
		t.Author = legacyTag(b[46:78])
		t.Platform = "NES"
		if b[123] == 0 {
			t.Chip = "NES APU"
		}
	case t.Format == "spc" && len(b) >= 256 && bytes.HasPrefix(b, []byte("SNES-SPC700 Sound File Data")) && b[35] == 0x1a:
		if b[35] == 0x1a {
			t.Title = legacyTag(b[46:78])
			if len(b) >= 209 && b[160] == '/' && b[163] == '/' {
				t.Author = legacyTag(b[177:209])
			}
		}
		t.Platform = "SNES"
		t.Chip = "SPC700"
	}
	return t
}
func (a *App) initMetadata() error {
	_, e := a.db.Exec("CREATE TABLE IF NOT EXISTS track_metadata (id TEXT NOT NULL, field TEXT NOT NULL, value TEXT NOT NULL, PRIMARY KEY(id,field))")
	if e != nil {
		return e
	}
	return a.initZX()
}
func metadataField(m *Metadata, key string) *string {
	switch key {
	case "title":
		return &m.Title
	case "author":
		return &m.Author
	case "group":
		return &m.Group
	case "year":
		return &m.Year
	case "platform":
		return &m.Platform
	case "chip":
		return &m.Chip
	}
	return nil
}
func (a *App) applyMetadata(ts []Track) error {
	if len(ts) == 0 {
		return nil
	}
	byID := make(map[string]int, len(ts))
	for i, t := range ts {
		byID[t.ID] = i
	}
	const automatic = "SELECT z.id,z.field,z.value,z.source_id,z.url,z.updated,z.method FROM zxart_metadata z WHERE NOT EXISTS (SELECT 1 FROM track_metadata m WHERE m.id=z.id AND m.field=z.field)"
	const manual = "SELECT id,field,value,0,'',0,'' FROM track_metadata"
	query := automatic + " UNION ALL " + manual
	args := []any{}
	// For a small station, folder or playlist, use the existing primary key
	// indexes. Large snapshots still use the original single sequential query.
	if len(ts) <= 800 {
		marks := strings.TrimSuffix(strings.Repeat("?,", len(ts)), ",")
		query = automatic + " AND z.id IN (" + marks + ") UNION ALL " + manual + " WHERE id IN (" + marks + ")"
		for i := 0; i < 2; i++ {
			for _, t := range ts {
				args = append(args, t.ID)
			}
		}
	}
	rows, e := a.db.Query(query, args...)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var id, key, value string
		var p MetadataOrigin
		if e = rows.Scan(&id, &key, &value, &p.ID, &p.URL, &p.Updated, &p.Method); e != nil {
			return e
		}
		if i, ok := byID[id]; ok {
			if f := metadataField(&ts[i].Metadata, key); f != nil {
				*f = value
				if p.ID != 0 {
					if ts[i].MetadataOrigins == nil {
						ts[i].MetadataOrigins = map[string]MetadataOrigin{}
					}
					ts[i].MetadataOrigins[key] = p
				}
			}
		}
	}
	return rows.Err()
}
func (a *App) updateMetadata(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	var p struct {
		IDs    []string           `json:"ids"`
		Fields map[string]*string `json:"fields"`
	}
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(&p) != nil || d.Decode(new(any)) != io.EOF || len(p.IDs) == 0 || len(p.IDs) > 10000 || len(p.Fields) == 0 {
		fail(w, 400, "Некорректный запрос метаданных (до 10 000 треков)")
		return
	}
	for key, value := range p.Fields {
		if metadataField(&Metadata{}, key) == nil {
			fail(w, 400, "Неизвестное поле")
			return
		}
		if value != nil {
			v := strings.TrimSpace(*value)
			if len(v) > 512 || strings.IndexFunc(v, unicode.IsControl) >= 0 {
				fail(w, 400, "Некорректное значение")
				return
			}
			*value = v
		}
	}
	a.scanMu.Lock()
	defer a.scanMu.Unlock()
	ids := map[string]bool{}
	a.mu.RLock()
	for _, id := range p.IDs {
		if _, ok := a.tracks[id]; !ok {
			a.mu.RUnlock()
			fail(w, 404, "Композиция не найдена")
			return
		}
		ids[id] = true
	}
	a.mu.RUnlock()
	tx, e := a.db.Begin()
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	defer tx.Rollback()
	for id := range ids {
		for key, value := range p.Fields {
			if value == nil {
				_, e = tx.Exec("DELETE FROM track_metadata WHERE id=? AND field=?", id, key)
				if e == nil {
					_, e = tx.Exec("DELETE FROM zxart_metadata WHERE id=? AND field=?", id, key)
				}
			} else {
				_, e = tx.Exec("INSERT INTO track_metadata(id,field,value) VALUES(?,?,?) ON CONFLICT(id,field) DO UPDATE SET value=excluded.value", id, key, *value)
			}
			if e != nil {
				fail(w, 500, "Ошибка БД")
				return
			}
		}
	}
	if e = tx.Commit(); e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	respond(w, map[string]int{"updated": len(ids)})
}
