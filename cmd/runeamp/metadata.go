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
	Title    string `json:"title,omitempty"`
	Author   string `json:"author,omitempty"`
	Group    string `json:"group,omitempty"`
	Year     string `json:"year,omitempty"`
	Platform string `json:"platform,omitempty"`
	Chip     string `json:"chip,omitempty"`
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
	case "pt3", "ts", "xm", "it", "nsf", "spc":
	default:
		return t
	}
	f, e := root.Open(name)
	if e != nil {
		return t
	}
	defer f.Close()
	b := make([]byte, 256)
	n, _ := io.ReadFull(f, b)
	b = b[:n]
	switch {
	case (t.Format == "pt3" || t.Format == "ts") && len(b) >= 203 &&
		(bytes.HasPrefix(b, []byte("ProTracker 3.")) || bytes.HasPrefix(b, []byte("Vortex Tracker"))) && bytes.EqualFold(b[62:66], []byte(" by ")):
		t.Title = metadataText(b[30:62])
		t.Author = metadataText(b[66:98])
	case t.Format == "xm" && len(b) >= 60 && bytes.HasPrefix(b, []byte("Extended Module: ")) && b[37] == 0x1a:
		t.Title = metadataText(b[17:37])
	case t.Format == "it" && len(b) >= 30 && bytes.HasPrefix(b, []byte("IMPM")):
		t.Title = metadataText(b[4:30])
	case t.Format == "nsf" && len(b) >= 128 && bytes.HasPrefix(b, []byte("NESM\x1a")):
		t.Title = metadataText(b[14:46])
		t.Author = metadataText(b[46:78])
		t.Platform = "NES"
		if b[123] == 0 {
			t.Chip = "NES APU"
		}
	case t.Format == "spc" && len(b) >= 256 && bytes.HasPrefix(b, []byte("SNES-SPC700 Sound File Data")) && b[35] == 0x1a:
		t.Title = metadataText(b[46:78])
		t.Platform = "SNES"
		t.Chip = "SPC700"
	}
	return t
}
func (a *App) initMetadata() error {
	_, e := a.db.Exec("CREATE TABLE IF NOT EXISTS track_metadata (id TEXT NOT NULL, field TEXT NOT NULL, value TEXT NOT NULL, PRIMARY KEY(id,field))")
	return e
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
	byID := make(map[string]int, len(ts))
	for i, t := range ts {
		byID[t.ID] = i
	}
	rows, e := a.db.Query("SELECT id,field,value FROM track_metadata")
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var id, key, value string
		if e = rows.Scan(&id, &key, &value); e != nil {
			return e
		}
		if i, ok := byID[id]; ok {
			if f := metadataField(&ts[i].Metadata, key); f != nil {
				*f = value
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
