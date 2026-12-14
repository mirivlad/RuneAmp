package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"
)

type claimCopies struct {
	Original *Track  `json:"original,omitempty"`
	Exact    []Track `json:"exact"`
	Possible []Track `json:"possible"`
	Skipped  int     `json:"skipped"`
	Hash     string  `json:"-"`
	Size     int64   `json:"-"`
}

func (a *App) findClaimCopies(ctx context.Context, id string) (claimCopies, error) {
	result := claimCopies{Exact: []Track{}, Possible: []Track{}}
	ts := a.trackSnapshot()
	if e := a.applyMetadata(ts); e != nil {
		return result, e
	}
	var original Track
	for _, t := range ts {
		if t.ID == id {
			original = t
			break
		}
	}
	if original.ID == "" {
		return result, nil
	}
	result.Original = &original
	result.Size = original.Size
	buf := make([]byte, 128<<10)
	hash, e := a.hashDuplicate(ctx, original, buf)
	if e != nil {
		return result, e
	}
	result.Hash = hash
	author, title := normalizeDuplicateTag(original.Author), normalizeDuplicateTag(original.Title)
	for _, t := range ts {
		if e := ctx.Err(); e != nil {
			return result, e
		}
		if t.ID == id {
			continue
		}
		if t.Size == original.Size {
			h, e := a.hashDuplicate(ctx, t, buf)
			if e != nil {
				result.Skipped++
			} else if h == hash {
				result.Exact = append(result.Exact, t)
				continue
			}
		}
		if author != "" && title != "" && normalizeDuplicateTag(t.Author) == author && normalizeDuplicateTag(t.Title) == title {
			result.Possible = append(result.Possible, t)
		}
	}
	sortTracks(result.Exact)
	sortTracks(result.Possible)
	return result, nil
}
func (a *App) claimCopies(w http.ResponseWriter, r *http.Request) {
	var p struct{ ID int64 }
	if !readQuery(w, r, &p, 4096) {
		return
	}
	var id string
	if e := a.db.QueryRow("SELECT track_id FROM rights_claims WHERE id=? AND state='pending'", p.ID).Scan(&id); e != nil {
		fail(w, 404, "Обращение недоступно")
		return
	}
	if !a.rightsCopyMu.TryLock() {
		fail(w, 429, "Поиск копий уже выполняется")
		return
	}
	defer a.rightsCopyMu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	result, e := a.findClaimCopies(ctx, id)
	if e != nil {
		fail(w, 409, "Не удалось проверить копии: пересканируйте библиотеку и повторите")
		return
	}
	respond(w, result)
}
func (a *App) hideClaimCopies(tx *sql.Tx, claim int64, id string, c claimCopies, selected []string) (int, error) {
	targets := map[string]bool{id: true}
	possible := map[string]bool{}
	for _, t := range c.Exact {
		targets[t.ID] = true
	}
	for _, t := range c.Possible {
		possible[t.ID] = true
	}
	for _, v := range selected {
		if !possible[v] {
			return 0, errors.New("Список возможных копий изменился")
		}
		targets[v] = true
	}
	for id := range targets {
		if _, e := tx.Exec("INSERT INTO publication_rights(track_id,license,evidence,visibility,sha256) VALUES(?,'unknown','','private','') ON CONFLICT(track_id) DO UPDATE SET visibility='private'", id); e != nil {
			return 0, e
		}
		if _, e := tx.Exec("INSERT OR IGNORE INTO rights_claim_targets(claim_id,track_id) VALUES(?,?)", claim, id); e != nil {
			return 0, e
		}
	}
	if c.Hash != "" {
		if _, e := tx.Exec("INSERT INTO rights_blocked_hashes(claim_id,sha256,size) VALUES(?,?,?)", claim, c.Hash, c.Size); e != nil {
			return 0, e
		}
	}
	return len(targets), nil
}

// Release only this claim's hash restriction. Existing tracks remain private
// until an administrator deliberately rechecks their licenses and republishes.
func (a *App) releaseClaim(w http.ResponseWriter, r *http.Request) {
	var p struct {
		ID   int64
		Note string
	}
	if !readQuery(w, r, &p, 8192) {
		return
	}
	if p.ID < 1 || len(p.Note) < 5 || len(p.Note) > 4000 {
		fail(w, 400, "Укажите основание снятия ограничения")
		return
	}
	if !a.rightsCopyMu.TryLock() {
		fail(w, 429, "Поиск копий уже выполняется")
		return
	}
	defer a.rightsCopyMu.Unlock()
	a.scanMu.Lock()
	defer a.scanMu.Unlock()
	var hash string
	var size int64
	e := a.db.QueryRow("SELECT sha256,size FROM rights_blocked_hashes WHERE claim_id=?", p.ID).Scan(&hash, &size)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		fail(w, 500, "Ошибка БД")
		return
	}
	exact := []string{}
	if hash != "" {
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer cancel()
		buf := make([]byte, 128<<10)
		for _, t := range a.trackSnapshot() {
			if t.Size != size {
				continue
			}
			h, e := a.hashDuplicate(ctx, t, buf)
			if e != nil {
				fail(w, 409, "Не удалось проверить все копии; пересканируйте библиотеку")
				return
			}
			if h == hash {
				exact = append(exact, t.ID)
			}
		}
	}
	tx, e := a.db.Begin()
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	defer tx.Rollback()
	res, e := tx.Exec("UPDATE rights_claims SET state='released',decision=? WHERE id=? AND state='hide'", p.Note, p.ID)
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	n, e := res.RowsAffected()
	if e != nil || n != 1 {
		fail(w, 404, "Обращение недоступно")
		return
	}
	for _, id := range exact {
		if _, e = tx.Exec("INSERT INTO publication_rights(track_id,license,evidence,visibility,sha256) VALUES(?,'unknown','','private','') ON CONFLICT(track_id) DO UPDATE SET visibility='private'", id); e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
	}
	if _, e = tx.Exec("DELETE FROM rights_blocked_hashes WHERE claim_id=?", p.ID); e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	if e = tx.Commit(); e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	respond(w, map[string]bool{"ok": true})
}
