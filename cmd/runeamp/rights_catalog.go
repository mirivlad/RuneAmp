package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

const rightsCatalogMaxUpload = 64 << 20
const rightsCatalogMaxPlain = 192 << 20
const rightsCatalogMaxRows = 1200000

type rightsCatalogRecord struct {
	SHA      string `json:"sha256"`
	MD5      string `json:"md5"`
	Filename string `json:"filename"`
	Title    string `json:"title"`
	Author   string `json:"author"`
	Format   string `json:"format"`
	Path     string `json:"path"`
	URL      string `json:"url"`
	License  string `json:"license"`
	Evidence string `json:"evidence"`
}

func validCatalogHash(v string, n int) bool {
	if v == "" {
		return true
	}
	if len(v) != 2*n {
		return false
	}
	_, e := hex.DecodeString(v)
	return e == nil
}
func validArchivePath(p string) bool {
	p = strings.TrimPrefix(p, "/")
	return p != "" && len(p) <= 2048 && path.Clean(p) == p && p != "." && p != ".." && !strings.HasPrefix(p, "../") && !strings.ContainsAny(p, "\\\x00\r\n")
}
func catalogRecordValid(v rightsCatalogRecord) bool {
	return validCatalogHash(v.SHA, 32) && validCatalogHash(v.MD5, 16) &&
		(v.SHA != "" || v.MD5 != "" || v.Filename != "" || v.Title != "" && v.Author != "" || v.Path != "") &&
		len(v.Filename) <= 512 && !strings.ContainsAny(v.Filename, "/\\\x00\r\n") && len(v.Title) <= 512 && len(v.Author) <= 512 && len(v.Format) <= 24 &&
		(v.Path == "" || validArchivePath(v.Path)) && validRightsURL(v.URL) &&
		(v.License == "" || validLicense(v.License) && v.License != "unknown" && len(v.Evidence) >= 4) && len(v.Evidence) <= 8192
}
func modlandRecord(line string) (rightsCatalogRecord, error) {
	v := rightsCatalogRecord{}
	if len(line) < 34 || line[32] != ' ' {
		return v, errors.New("ожидается MD5 и путь ModLand")
	}
	v.MD5 = strings.ToLower(line[:32])
	v.Path = strings.TrimSpace(line[33:])
	if !validArchivePath(v.Path) || !validCatalogHash(v.MD5, 16) {
		return v, errors.New("некорректный MD5 или путь")
	}
	parts := strings.Split(v.Path, "/")
	if len(parts) < 2 {
		return v, errors.New("нет каталога формата")
	}
	v.Filename = path.Base(v.Path)
	if len(parts) >= 3 {
		v.Author = parts[1]
	}
	v.Format = strings.ToLower(strings.TrimPrefix(path.Ext(v.Filename), "."))
	if len(v.Format) > 24 || formatInfo(v.Format).Family == "" {
		v.Format = ""
	}
	if parts[0] == "HVSC" {
		v.Author = ""
		for i, s := range parts {
			if strings.EqualFold(s, "MUSICIANS") && len(parts) > i+3 {
				v.Author = parts[i+2]
				break
			}
		}
	}
	v.URL = (&url.URL{Scheme: "https", Host: "ftp.modland.com", Path: "/pub/modules/" + v.Path}).String()
	v.Evidence = "ModLand: " + v.Path
	return v, nil
}
func openCatalogPayload(data []byte, kind string) (io.Reader, func(), error) {
	if kind != "modland" || !bytes.HasPrefix(data, []byte("PK\x03\x04")) {
		return bytes.NewReader(data), func() {}, nil
	}
	z, e := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if e != nil {
		return nil, nil, e
	}
	if len(z.File) != 1 || path.Base(z.File[0].Name) != "allmods_md5.txt" || z.File[0].UncompressedSize64 > rightsCatalogMaxPlain || z.File[0].FileInfo().IsDir() {
		return nil, nil, errors.New("ожидается официальный ZIP allmods_md5.txt")
	}
	f, e := z.File[0].Open()
	if e != nil {
		return nil, nil, e
	}
	return f, func() { f.Close() }, nil
}

// Import complete snapshots atomically. No network I/O in the transaction.
// On a parse error, cancellation or empty file the old catalog remains intact.
func (a *App) importRightsCatalog(ctx context.Context, id, kind string, data []byte) (int, error) {
	if !validRightsCatalogKind(id, kind) {
		return 0, errors.New("неизвестный каталог или формат")
	}
	catalogProgress(ctx, func(j *rightsCatalogJob) { j.Phase = "parsing"; j.Processed = 0 })
	if kind == "demozoo-sql-gz" || kind == "scene-list" {
		var e error
		if kind == "demozoo-sql-gz" {
			data, e = demozooCatalogJSONL(ctx, bytes.NewReader(data))
		} else {
			data, e = sceneCatalogJSONL(ctx, bytes.NewReader(data))
		}
		if e != nil {
			return 0, e
		}
		kind = "jsonl"
	}
	if kind == "sndh-zip" || kind == "amp-html" || kind == "botb-json" {
		var e error
		if kind == "sndh-zip" {
			data, e = sndhCatalogJSONL(ctx, data)
		} else if kind == "botb-json" {
			data, e = botbCatalogJSONL(ctx, data)
		} else {
			data, e = ampCatalogJSONL(data)
		}
		if e != nil {
			return 0, e
		}
		kind = "jsonl"
	}
	reader, closeFn, e := openCatalogPayload(data, kind)
	if e != nil {
		return 0, e
	}
	defer closeFn()
	// Write a new generation in short transactions. Readers still see the
	// previous complete generation until the final pointer transaction commits.
	var active string
	if e = a.db.QueryRowContext(ctx, "SELECT coalesce((SELECT storage FROM rights_catalog_active WHERE provider=?),?)", id, id).Scan(&active); e != nil {
		return 0, e
	}
	catalogProgress(ctx, func(j *rightsCatalogJob) { j.Phase = "preparing"; j.Processed = 0 })
	if e = a.cleanupCatalogVersions(ctx, id, active); e != nil {
		return 0, e
	}
	var nonce [16]byte
	if _, e = rand.Read(nonce[:]); e != nil {
		return 0, e
	}
	storage := id + "#" + hex.EncodeToString(nonce[:])
	if _, e = a.db.ExecContext(ctx, "INSERT INTO rights_catalog_versions(provider,storage) VALUES(?,?)", id, storage); e != nil {
		return 0, e
	}
	published := false
	defer func() {
		if !published {
			cleanupCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			if sink, ok := ctx.Value(catalogProgressKey{}).(catalogProgressSink); ok {
				cleanupCtx = context.WithValue(cleanupCtx, catalogProgressKey{}, sink)
				catalogProgress(cleanupCtx, func(j *rightsCatalogJob) { j.Phase = "discarding"; j.Processed = 0 })
			}
			defer cancel()
			if err := a.deleteCatalogVersion(cleanupCtx, storage); err != nil {
				log.Printf("catalog %s: deferred cleanup: %v", id, err)
			}
		}
	}()
	count, records := 0, 0
	batch := make([]rightsCatalogRecord, 0, catalogBatchSize)
	catalogProgress(ctx, func(j *rightsCatalogJob) { j.Phase = "indexing"; j.Count = 0; j.Processed = 0 })
	flushBatch := func() error {
		if len(batch) == 0 {
			return nil
		}
		n, e := a.commitCatalogBatch(ctx, storage, batch)
		if e != nil {
			return e
		}
		count += n
		batch = batch[:0]
		catalogProgress(ctx, func(j *rightsCatalogJob) { j.Count = count })
		return nil
	}
	insert := func(v rightsCatalogRecord) error {
		records++
		if records > rightsCatalogMaxRows {
			return errors.New("слишком много записей")
		}
		if !catalogRecordValid(v) {
			return errors.New("некорректные поля каталога")
		}
		batch = append(batch, v)
		if len(batch) >= catalogBatchSize {
			return flushBatch()
		}
		return nil
	}
	limited := &io.LimitedReader{R: reader, N: rightsCatalogMaxPlain + 1}
	scanner := bufio.NewScanner(limited)
	scanner.Buffer(make([]byte, 65536), 65536)
	var stilPath string
	var stilText strings.Builder
	flush := func() error {
		if stilPath == "" {
			return nil
		}
		text := trimRightsText(stilText.String(), 2000)
		v := rightsCatalogRecord{Path: stilPath, Filename: path.Base(stilPath), Format: "sid", URL: "https://hvsc.c64.org/info", Evidence: "STIL: " + stilPath + "\n" + text}
		// Only provenance is imported; comments often refer to the original
		// composition, a cover, or one subsong rather than a whole file.
		e := insert(v)
		stilPath = ""
		stilText.Reset()
		return e
	}
	line := 0
	for scanner.Scan() {
		line++
		if e = ctx.Err(); e != nil {
			return 0, e
		}
		raw := strings.TrimRight(scanner.Text(), "\r")
		if !utf8.ValidString(raw) {
			raw = strings.ToValidUTF8(raw, "�")
		}
		if kind == "stil" {
			if strings.HasPrefix(raw, "/") {
				if e = flush(); e != nil {
					return 0, fmt.Errorf("строка %d: %w", line, e)
				}
				if validArchivePath(raw) && strings.EqualFold(path.Ext(raw), ".sid") {
					stilPath = raw
				}
			} else if stilPath != "" && stilText.Len() < 8000 {
				stilText.WriteString(raw + "\n")
			}
			continue
		}
		if strings.TrimSpace(raw) == "" || strings.HasPrefix(raw, "#") {
			continue
		}
		var v rightsCatalogRecord
		if kind == "modland" {
			v, e = modlandRecord(raw)
		} else {
			dec := json.NewDecoder(strings.NewReader(raw))
			dec.DisallowUnknownFields()
			e = dec.Decode(&v)
			if e == nil {
				var extra any
				if dec.Decode(&extra) != io.EOF {
					e = errors.New("ожидается одна JSON-запись в строке")
				}
			}
		}
		if e == nil {
			e = insert(v)
		}
		if e != nil {
			return 0, fmt.Errorf("строка %d: %w", line, e)
		}
	}
	if e = scanner.Err(); e != nil {
		return 0, e
	}
	if limited.N <= 0 {
		return 0, errors.New("слишком большой распакованный каталог")
	}
	if kind == "stil" {
		if e = flush(); e != nil {
			return 0, e
		}
	}
	if e = flushBatch(); e != nil {
		return 0, e
	}
	if count == 0 {
		return 0, errors.New("каталог пуст")
	}
	tx, e := a.db.BeginTx(ctx, nil)
	if e != nil {
		return 0, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, "INSERT INTO rights_catalog_active(provider,storage) VALUES(?,?) ON CONFLICT(provider) DO UPDATE SET storage=excluded.storage", id, storage); e != nil {
		return 0, e
	}
	if _, e = tx.ExecContext(ctx, "INSERT INTO rights_catalog_state(provider,updated,count) VALUES(?,?,?) ON CONFLICT(provider) DO UPDATE SET updated=excluded.updated,count=excluded.count", id, time.Now().Unix(), count); e != nil {
		return 0, e
	}
	if _, e = tx.ExecContext(ctx, "DELETE FROM rights_catalog_refresh WHERE provider=?", id); e != nil {
		return 0, e
	}
	if e = tx.Commit(); e != nil {
		return 0, e
	}
	published = true
	catalogProgress(ctx, func(j *rightsCatalogJob) { j.Phase = "cleanup"; j.Count = count; j.Processed = 0 })
	// The pointer is committed. Cleanup failure must not invalidate the new
	// generation; its registry entry permits retry on the next import.
	if e = a.cleanupCatalogVersions(ctx, id, storage); e != nil {
		log.Printf("catalog %s: deferred cleanup: %v", id, e)
	}
	return count, nil
}

const catalogBatchSize = 1000

func (a *App) commitCatalogBatch(ctx context.Context, storage string, batch []rightsCatalogRecord) (int, error) {
	tx, e := a.db.BeginTx(ctx, nil)
	if e != nil {
		return 0, e
	}
	defer tx.Rollback()
	stmt, e := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO rights_catalog(provider,record_key,sha,md5,filename,title,author,format,archive_path,source,license,evidence,display_author) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if e != nil {
		return 0, e
	}
	defer stmt.Close()
	count := 0
	for _, v := range batch {
		raw, _ := json.Marshal(v)
		archivePath := ""
		if v.Path != "" {
			archivePath = strings.ToLower("/" + strings.TrimLeft(v.Path, "/"))
		}
		r, e := stmt.ExecContext(ctx, storage, rightsDigest(string(raw)), strings.ToLower(v.SHA), strings.ToLower(v.MD5), rightsKey(v.Filename), rightsKey(v.Title), rightsKey(v.Author), strings.ToLower(v.Format), archivePath, v.URL, v.License, v.Evidence, v.Author)
		if e != nil {
			return 0, e
		}
		n, e := r.RowsAffected()
		if e != nil {
			return 0, e
		}
		count += int(n)
	}
	if e = tx.Commit(); e != nil {
		return 0, e
	}
	return count, nil
}
func (a *App) deleteCatalogVersion(ctx context.Context, storage string) error {
	for {
		r, e := a.db.ExecContext(ctx, "DELETE FROM rights_catalog WHERE rowid IN (SELECT rowid FROM rights_catalog WHERE provider=? LIMIT ?)", storage, catalogBatchSize)
		if e != nil {
			return e
		}
		n, e := r.RowsAffected()
		if e != nil {
			return e
		}
		if n == 0 {
			break
		}
		catalogProgress(ctx, func(j *rightsCatalogJob) { j.Processed += int(n) })
	}
	_, e := a.db.ExecContext(ctx, "DELETE FROM rights_catalog_versions WHERE storage=?", storage)
	return e
}
func (a *App) cleanupCatalogVersions(ctx context.Context, id, active string) error {
	// Legacy snapshots used the source ID itself. New snapshots are registered
	// before inserting rows, so an interrupted import is reclaimable on retry.
	rows, e := a.db.QueryContext(ctx, "SELECT storage FROM rights_catalog_versions WHERE provider=? AND storage<>?", id, active)
	if e != nil {
		return e
	}
	keys := []string{}
	for rows.Next() {
		var key string
		if e = rows.Scan(&key); e != nil {
			rows.Close()
			return e
		}
		keys = append(keys, key)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	if active != id {
		keys = append(keys, id)
	}
	for _, key := range keys {
		if e = a.deleteCatalogVersion(ctx, key); e != nil {
			return e
		}
	}
	return nil
}

type rightsCatalogJob struct {
	Phase          string `json:"phase,omitempty"`
	Started        int64  `json:"started,omitempty"`
	Updated        int64  `json:"updated,omitempty"`
	Bytes          int64  `json:"bytes,omitempty"`
	TotalBytes     int64  `json:"totalBytes,omitempty"`
	BytesPerSecond int64  `json:"bytesPerSecond,omitempty"`
	Processed      int    `json:"processed,omitempty"`
	State          string `json:"state"`
	Provider       string `json:"provider,omitempty"`
	Count          int    `json:"count"`
	Error          string `json:"error,omitempty"`
}

func (a *App) catalogJobState() rightsCatalogJob {
	a.rightsCatalogMu.Lock()
	defer a.rightsCatalogMu.Unlock()
	v := a.rightsCatalogJob
	if v.State == "" {
		v.State = "idle"
	}
	return v
}
func (a *App) setCatalogJob(v rightsCatalogJob) {
	a.rightsCatalogMu.Lock()
	now := time.Now().Unix()
	old := a.rightsCatalogJob
	if old.Provider == v.Provider && (old.State == "downloading" || old.State == "indexing") && v.State != "downloading" {
		v.Started = old.Started
		v.Bytes = old.Bytes
		v.TotalBytes = old.TotalBytes
		v.BytesPerSecond = old.BytesPerSecond
	}
	if v.Started == 0 {
		v.Started = now
	}
	v.Updated = now
	a.rightsCatalogJob = v
	a.rightsCatalogMu.Unlock()
}
func (a *App) rightsCatalogStatus(w http.ResponseWriter, r *http.Request) {
	respond(w, a.catalogJobState())
}
func downloadModlandCatalog(ctx context.Context, c *http.Client) ([]byte, error) {
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		b, e := archiveGet(ctx, c, "https://ftp.modland.com/pub/documents/allmods_md5.zip", rightsCatalogMaxUpload)
		if e == nil {
			return b, nil
		}
		err = e
		var ne archiveNetworkError
		var status archiveHTTPError
		retry := errors.As(e, &ne) || errors.As(e, &status) && status.Code >= 500
		if !retry || ctx.Err() != nil || attempt == 1 {
			break
		}
		timer := time.NewTimer(2 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, archiveNetworkFailure(ctx.Err())
		case <-timer.C:
		}
	}
	return nil, err
}
func (a *App) rightsCatalogImport(w http.ResponseWriter, r *http.Request) {
	id, kind := r.URL.Query().Get("provider"), r.URL.Query().Get("format")
	if !validRightsCatalogKind(id, kind) {
		fail(w, 400, "Неизвестный каталог или формат")
		return
	}
	download := r.URL.Query().Get("download") == "1"
	if download && !officialCatalogKind(id, kind) {
		fail(w, 400, "У этого источника нет поддерживаемой официальной выгрузки")
		return
	}
	if !a.rightsSearchMu.TryLock() {
		fail(w, 409, "Выполняется поиск или импорт каталога")
		return
	}
	handed := false
	defer func() {
		if !handed {
			a.rightsSearchMu.Unlock()
		}
	}()
	if a.rightsSearchCancel != nil {
		fail(w, 409, "Остановите задание поиска перед импортом")
		return
	}
	var state string
	if e := a.db.QueryRow("SELECT state FROM rights_search_job WHERE id=1").Scan(&state); e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	if state == "paused" || state == "running" {
		fail(w, 409, "Завершите или отмените текущее задание поиска")
		return
	}
	if !a.rightsLookupMu.TryLock() {
		fail(w, 409, "Выполняется другой поиск")
		return
	}
	defer func() {
		if !handed {
			a.rightsLookupMu.Unlock()
		}
	}()
	var b []byte
	var dump *os.File
	if !download && kind == "demozoo-sql-gz" {
		var e error
		if r.ContentLength > demozooDumpMax {
			fail(w, 413, "Дамп превышает 512 МиБ")
			return
		}
		dump, e = a.createCatalogTemp(r.ContentLength)
		if e != nil {
			fail(w, 507, e.Error())
			return
		}
		n, e := io.Copy(dump, http.MaxBytesReader(w, r.Body, demozooDumpMax))
		if e != nil || n == 0 {
			closeCatalogTemp(dump)
			var large *http.MaxBytesError
			if errors.As(e, &large) {
				fail(w, 413, "Дамп превышает 512 МиБ")
			} else if errors.Is(e, syscall.ENOSPC) {
				fail(w, 507, catalogWriteError(e).Error())
			} else if e != nil {
				fail(w, 400, catalogWriteError(e).Error())
			} else {
				fail(w, 400, "Дамп пуст")
			}
			return
		}
	} else if !download {
		limit := int64(rightsCatalogMaxUpload)
		if kind == "sndh-zip" {
			limit = sndhCatalogMaxUpload
		}
		var e error
		b, e = io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
		if e != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(e, &tooLarge) {
				fail(w, 413, fmt.Sprintf("Файл превышает лимит %d МиБ", limit>>20))
			} else {
				fail(w, 400, "Не удалось прочитать загруженный файл")
			}
			return
		}
		if len(b) == 0 {
			fail(w, 400, "Файл каталога пуст")
			return
		}
	}
	job := rightsCatalogJob{Provider: id, State: "indexing"}
	if download {
		job.State = "downloading"
	}
	a.setCatalogJob(job)
	job = a.catalogJobState()
	handed = true
	go func() {
		defer a.rightsSearchMu.Unlock()
		defer a.rightsLookupMu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
		defer cancel()
		ctx = a.withCatalogProgress(ctx)
		if download {
			_, _ = a.refreshOfficialCatalog(ctx, id, kind)
			return
		}
		var e error
		if dump != nil {
			defer closeCatalogTemp(dump)
			_, e = dump.Seek(0, io.SeekStart)
			if e == nil {
				catalogProgress(ctx, func(j *rightsCatalogJob) { j.Phase = "parsing" })
				b, e = demozooCatalogJSONL(ctx, dump)
			}
			if e != nil {
				a.setCatalogJob(rightsCatalogJob{State: "failed", Provider: id, Error: e.Error()})
				return
			}
			kind = "jsonl"
		}
		a.setCatalogJob(rightsCatalogJob{State: "indexing", Provider: id})
		count, e := a.importRightsCatalog(ctx, id, kind, b)
		if e != nil {
			a.setCatalogJob(rightsCatalogJob{State: "failed", Provider: id, Error: "Импорт не выполнен: " + e.Error()})
			return
		}
		a.setCatalogJob(rightsCatalogJob{State: "done", Provider: id, Count: count})
	}()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	respond(w, job)
}

var officialCatalogFormats = map[string]string{"modland": "modland", "sndh": "sndh-zip", "demozoo": "demozoo-sql-gz", "scene": "scene-list", "hvsc": "stil"}

func officialCatalogKind(id, kind string) bool {
	return kind != "" && officialCatalogFormats[id] == kind
}

// A single official import path serves both explicit refresh and the search
// worker. The caller serializes it against other catalog/lookup operations.
func (a *App) refreshOfficialCatalog(ctx context.Context, id, kind string) (count int, err error) {
	if !officialCatalogKind(id, kind) {
		return 0, errors.New("У источника нет официальной выгрузки")
	}
	a.setCatalogJob(rightsCatalogJob{State: "downloading", Provider: id})
	ctx = a.withCatalogProgress(ctx)
	defer func() {
		job := rightsCatalogJob{State: "done", Provider: id, Count: count}
		message := ""
		if err != nil {
			job.State = "failed"
			job.Error = err.Error()
			message = job.Error
		}
		a.setCatalogJob(job)
		if !errors.Is(ctx.Err(), context.Canceled) {
			_, _ = a.db.Exec("INSERT INTO rights_catalog_refresh(provider,attempted,error) VALUES(?,?,?) ON CONFLICT(provider) DO UPDATE SET attempted=excluded.attempted,error=excluded.error", id, time.Now().Unix(), message)
		}
	}()
	var b []byte
	switch id {
	case "demozoo":
		dump, e := a.downloadDemozooDump(ctx, archiveClient())
		if e != nil {
			return 0, e
		}
		defer closeCatalogTemp(dump)
		if _, e = dump.Seek(0, io.SeekStart); e != nil {
			return 0, catalogWriteError(e)
		}
		a.setCatalogJob(rightsCatalogJob{State: "indexing", Provider: id, Phase: "parsing"})
		b, err = demozooCatalogJSONL(ctx, dump)
		kind = "jsonl"
	case "modland":
		c := archiveClient()
		c.Timeout = 90 * time.Second
		b, err = downloadModlandCatalog(ctx, c)
	case "hvsc":
		c := archiveClient()
		c.Timeout = 90 * time.Second
		b, err = archiveGet(ctx, c, "https://hvsc.brona.dk/HVSC/C64Music/DOCUMENTS/STIL.txt", rightsCatalogMaxUpload)
		if err == nil && !bytes.Contains(b[:min(len(b), 8192)], []byte("STIL")) {
			err = errors.New("Ответ зеркала не является STIL.txt")
		}
	case "scene":
		c := archiveClient()
		c.Timeout = 10 * time.Minute
		b, err = archiveGet(ctx, c, sceneIndexURL, rightsCatalogMaxUpload)
	case "sndh":
		b, err = downloadSNDHIndex(ctx)
	}
	if err != nil {
		return 0, err
	}
	a.setCatalogJob(rightsCatalogJob{State: "indexing", Provider: id})
	return a.importRightsCatalog(ctx, id, kind, b)
}

func (a *App) createCatalogTemp(expected int64) (*os.File, error) {
	if expected > demozooDumpMax {
		return nil, errors.New("Дамп превышает 512 МиБ")
	}
	if a.dataDir == "" {
		return nil, errors.New("Не задан каталог данных RuneAmp")
	}
	dir := filepath.Join(a.dataDir, "tmp")
	if e := os.MkdirAll(dir, 0700); e != nil {
		return nil, catalogWriteError(e)
	}
	var stat syscall.Statfs_t
	if e := syscall.Statfs(dir, &stat); e != nil {
		return nil, fmt.Errorf("Не удалось проверить место в каталоге данных: %w", e)
	}
	if expected <= 0 {
		expected = demozooDumpMax
	}
	// Reserve additional space for SQLite, not merely the compressed download.
	need := uint64(expected) + (64 << 20)
	free := uint64(stat.Bavail) * uint64(stat.Bsize)
	if free < need {
		return nil, fmt.Errorf("Недостаточно места в каталоге данных: свободно %d МиБ, требуется не менее %d МиБ", free>>20, (need+(1<<20)-1)>>20)
	}
	f, e := os.CreateTemp(dir, "runeamp-demozoo-*.sql.gz")
	if e != nil {
		return nil, catalogWriteError(e)
	}
	return f, nil
}
func closeCatalogTemp(f *os.File) {
	if f != nil {
		_ = f.Close()
		_ = os.Remove(f.Name())
	}
}
func catalogWriteError(e error) error {
	if errors.Is(e, syscall.ENOSPC) {
		return errors.New("Недостаточно места на диске (ENOSPC) при записи временного каталога")
	}
	if errors.Is(e, syscall.EDQUOT) {
		return errors.New("Превышена дисковая квота при записи временного каталога")
	}
	if errors.Is(e, os.ErrPermission) || errors.Is(e, syscall.EROFS) {
		return errors.New("Нет доступа на запись в каталог данных")
	}
	var pe *os.PathError
	if errors.As(e, &pe) {
		return fmt.Errorf("Ошибка временного файла: %w", e)
	}
	return archiveNetworkFailure(e)
}
func (a *App) downloadDemozooDump(ctx context.Context, c *http.Client) (*os.File, error) {
	c.Timeout = 5 * time.Minute
	req, e := http.NewRequestWithContext(ctx, "GET", demozooDumpURL, nil)
	if e != nil {
		return nil, e
	}
	req.Header.Set("User-Agent", "RuneAmp rights lookup (+https://github.com/mirivlad/RuneAmp)")
	resp, e := c.Do(req)
	if e != nil {
		return nil, archiveNetworkFailure(e)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, archiveHTTPError{resp.StatusCode}
	}
	f, e := a.createCatalogTemp(resp.ContentLength)
	if e != nil {
		return nil, e
	}
	n, e := io.Copy(f, io.LimitReader(catalogDownloadBody(ctx, resp.Body, resp.ContentLength), demozooDumpMax+1))
	if e == nil {
		switch {
		case n > demozooDumpMax:
			e = errors.New("Дамп превышает 512 МиБ")
		case n == 0:
			e = errors.New("Сервер вернул пустой дамп")
		case resp.ContentLength >= 0 && n != resp.ContentLength:
			e = fmt.Errorf("Неполная загрузка дампа: получено %d из %d байт", n, resp.ContentLength)
		}
	} else {
		e = fmt.Errorf("Получено %d байт: %w", n, catalogWriteError(e))
	}
	if e != nil {
		closeCatalogTemp(f)
		return nil, e
	}
	return f, nil
}

const catalogFreshness = 7 * 24 * time.Hour

type catalogRefreshFunc func(context.Context, string, string) (int, error)

func (a *App) refreshSelectedCatalogs(ctx context.Context, refresh catalogRefreshFunc) (bool, error) {
	changed := false
	for _, p := range a.rightsProviderList(nil, nil) {
		if e := ctx.Err(); e != nil {
			return changed, e
		}
		kind := officialCatalogFormats[p.ID]
		if kind == "" || !p.Enabled {
			continue
		}
		var count int
		var updated int64
		e := a.db.QueryRow("SELECT count,updated FROM rights_catalog_state WHERE provider=?", p.ID).Scan(&count, &updated)
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			return changed, e
		}
		if count > 0 && updated >= time.Now().Add(-catalogFreshness).Unix() {
			continue
		}
		jobCtx, cancel := context.WithTimeout(ctx, 20*time.Minute)
		_, e = refresh(jobCtx, p.ID, kind)
		cancel()
		if ctx.Err() != nil {
			return changed, ctx.Err()
		}
		// Individual source errors must not abort the search. Error status is
		// persisted by refreshOfficialCatalog; the old snapshot remains intact.
		if e != nil {
			continue
		}
		changed = true
	}
	return changed, nil
}
