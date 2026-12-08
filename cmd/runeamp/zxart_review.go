package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
)

// Strict comparisons for automatic decisions: don't collapse punctuation
// or remove spaces as the broader candidate search does.
func zxStrict(s string) string { return strings.ToLower(strings.Join(strings.Fields(zxText(s)), " ")) }
func zxFilename(s string) string {
	if x, e := url.PathUnescape(s); e == nil {
		s = x
	}
	return zxStrict(path.Base(s))
}
func zxConfidence(t Track, rs []zxRecord) (string, int64) {
	if len(rs) == 0 {
		return "ambiguous", 0
	}
	// Legacy rows may have been truncated at eight. Never infer uniqueness
	// from a potentially incomplete list.
	if len(rs) >= 8 {
		return "ambiguous", 0
	}
	title, author, name := zxStrict(t.Title), zxStrict(t.Author), zxFilename(t.Name)
	tags, files := []int64{}, []int64{}
	for _, r := range rs {
		if zxFormat(r) != t.Format || !zxURL(r.URL, false) {
			continue
		}
		if title != "" && author != "" && title == zxStrict(r.Title) && author == zxStrict(r.Author) {
			tags = append(tags, r.ID)
		}
		if name != "" && name != "." && name == zxFilename(r.Filename) {
			files = append(files, r.ID)
		}
	}
	if len(tags) == 1 {
		return "tags", tags[0]
	}
	if len(tags) > 1 {
		return "ambiguous", 0
	}
	if len(files) == 1 {
		return "filename", files[0]
	}
	if len(files) > 1 {
		return "ambiguous", 0
	}
	if len(rs) == 1 && zxFormat(rs[0]) == t.Format && zxURL(rs[0].URL, false) {
		return "single", rs[0].ID
	}
	return "ambiguous", 0
}

type zxReviewItem struct {
	ID         string `json:"id"`
	Confidence string `json:"confidence"`
	SourceID   int64  `json:"sourceID,omitempty"`
}

func (a *App) zxReview(w http.ResponseWriter, r *http.Request) {
	rows, e := a.db.QueryContext(r.Context(), "SELECT record FROM zxart_matches WHERE json_extract(record,'$.state')='proposed' ORDER BY id")
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	defer rows.Close()
	items := []zxReviewItem{}
	for rows.Next() {
		var raw string
		var m zxMatch
		if e = rows.Scan(&raw); e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		if json.Unmarshal([]byte(raw), &m) != nil {
			continue
		}
		a.mu.RLock()
		t, ok := a.tracks[m.TrackID]
		a.mu.RUnlock()
		if !ok {
			continue
		}
		level, id := zxConfidence(t, m.Records)
		items = append(items, zxReviewItem{m.TrackID, level, id})
	}
	if rows.Err() != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	respond(w, items)
}

type zxReviewChoice struct {
	ID       string `json:"id"`
	SourceID int64  `json:"sourceID"`
}
type zxReviewResult struct {
	Applied int `json:"applied"`
	Skipped int `json:"skipped"`
}

// Bounded batches keep the database lock short and allow retrying interrupted
// requests. No network access; all candidates are already in SQLite.
func (a *App) zxBulkApprove(w http.ResponseWriter, r *http.Request) {
	a.zxMu.Lock()
	defer a.zxMu.Unlock()
	if a.zxCancel != nil {
		fail(w, 409, "Приостановите задачу перед подтверждением")
		return
	}
	var p struct {
		Mode  string           `json:"mode"`
		Items []zxReviewChoice `json:"items"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 65536)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(&p) != nil || d.Decode(new(any)) != io.EOF || len(p.Items) == 0 || len(p.Items) > 128 || !zxValidMode(p.Mode) {
		fail(w, 400, "Некорректный запрос")
		return
	}
	a.scanMu.Lock()
	defer a.scanMu.Unlock()
	result, e := a.zxApplyReview(r.Context(), p.Items, p.Mode)
	if e != nil {
		fail(w, 500, e.Error())
		return
	}
	respond(w, result)
}
func zxValidMode(m string) bool { return m == "fill" || m == "update" || m == "force" }
func (a *App) zxApplyReview(ctx context.Context, items []zxReviewChoice, mode string) (zxReviewResult, error) {
	result := zxReviewResult{}
	tx, e := a.db.BeginTx(ctx, nil)
	if e != nil {
		return result, e
	}
	defer tx.Rollback()
	buf := make([]byte, 128<<10)
	for _, choice := range items {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		var raw string
		var m zxMatch
		e = tx.QueryRow("SELECT record FROM zxart_matches WHERE id=?", choice.ID).Scan(&raw)
		if errors.Is(e, sql.ErrNoRows) {
			result.Skipped++
			continue
		}
		if e != nil {
			return result, e
		}
		if json.Unmarshal([]byte(raw), &m) != nil || m.State != "proposed" {
			result.Skipped++
			continue
		}
		a.mu.RLock()
		t, ok := a.tracks[choice.ID]
		a.mu.RUnlock()
		if !ok {
			result.Skipped++
			continue
		}
		level, id := zxConfidence(t, m.Records)
		if id == 0 || id != choice.SourceID {
			result.Skipped++
			continue
		}
		h, e := a.hashDuplicate(ctx, t, buf)
		if e != nil || h != m.SHA {
			result.Skipped++
			continue
		}
		for _, candidate := range m.Records {
			if candidate.ID == id {
				method := "bulk"
				if level == "tags" {
					method = "tags"
				}
				if e = zxApply(tx, t, candidate, h, mode, method); e != nil {
					return result, e
				}
				m.State = "approved"
				m.Method = method
				m.Records = []zxRecord{candidate}
				b, _ := json.Marshal(m)
				if _, e = tx.Exec("UPDATE zxart_matches SET record=? WHERE id=?", string(b), choice.ID); e != nil {
					return result, e
				}
				result.Applied++
				break
			}
		}
	}
	if e = tx.Commit(); e != nil {
		return zxReviewResult{}, e
	}
	return result, nil
}
