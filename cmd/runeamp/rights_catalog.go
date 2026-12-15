package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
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
	tx, e := a.db.BeginTx(ctx, nil)
	if e != nil {
		return 0, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, "DELETE FROM rights_catalog WHERE provider=?", id); e != nil {
		return 0, e
	}
	stmt, e := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO rights_catalog(provider,record_key,sha,md5,filename,title,author,format,archive_path,source,license,evidence,display_author) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if e != nil {
		return 0, e
	}
	defer stmt.Close()
	count, records := 0, 0
	insert := func(v rightsCatalogRecord) error {
		records++
		if records > rightsCatalogMaxRows {
			return errors.New("слишком много записей")
		}
		if !catalogRecordValid(v) {
			return errors.New("некорректные поля каталога")
		}
		// Catalog rows are informational only, including all imported license fields.
		raw, _ := json.Marshal(v)
		archivePath := ""
		if v.Path != "" {
			archivePath = strings.ToLower("/" + strings.TrimLeft(v.Path, "/"))
		}
		r, e := stmt.ExecContext(ctx, id, rightsDigest(string(raw)), strings.ToLower(v.SHA), strings.ToLower(v.MD5), rightsKey(v.Filename), rightsKey(v.Title), rightsKey(v.Author), strings.ToLower(v.Format), archivePath, v.URL, v.License, v.Evidence, v.Author)
		if e != nil {
			return e
		}
		n, e := r.RowsAffected()
		count += int(n)
		return e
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
	if count == 0 {
		return 0, errors.New("каталог пуст")
	}
	if _, e = tx.ExecContext(ctx, "INSERT INTO rights_catalog_state(provider,updated,count) VALUES(?,?,?) ON CONFLICT(provider) DO UPDATE SET updated=excluded.updated,count=excluded.count", id, time.Now().Unix(), count); e != nil {
		return 0, e
	}
	if e = tx.Commit(); e != nil {
		return 0, e
	}
	return count, nil
}

type rightsCatalogJob struct {
	State    string `json:"state"`
	Provider string `json:"provider,omitempty"`
	Count    int    `json:"count"`
	Error    string `json:"error,omitempty"`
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
		dump, e = os.CreateTemp("", "runeamp-demozoo-*.sql.gz")
		if e != nil {
			fail(w, 500, "Не удалось создать временный файл")
			return
		}
		n, e := io.Copy(dump, http.MaxBytesReader(w, r.Body, demozooDumpMax))
		if e != nil || n == 0 {
			dump.Close()
			os.Remove(dump.Name())
			fail(w, 400, "Не удалось принять дамп Demozoo (до 512 МиБ)")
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
	handed = true
	go func() {
		defer a.rightsSearchMu.Unlock()
		defer a.rightsLookupMu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
		defer cancel()
		var e error
		if kind == "demozoo-sql-gz" {
			if download {
				dump, e = downloadDemozooDump(ctx)
			}
			if e == nil {
				defer os.Remove(dump.Name())
				defer dump.Close()
				_, e = dump.Seek(0, io.SeekStart)
			}
			if e == nil {
				a.setCatalogJob(rightsCatalogJob{State: "indexing", Provider: id})
				b, e = demozooCatalogJSONL(ctx, dump)
			}
			if e != nil {
				a.setCatalogJob(rightsCatalogJob{State: "failed", Provider: id, Error: "Demozoo: " + e.Error()})
				return
			}
			kind = "jsonl"
		} else if download {
			if id == "modland" {
				c := archiveClient()
				c.Timeout = 90 * time.Second
				b, e = downloadModlandCatalog(ctx, c)
			} else if id == "hvsc" {
				c := archiveClient()
				c.Timeout = 90 * time.Second
				b, e = archiveGet(ctx, c, "https://hvsc.brona.dk/HVSC/C64Music/DOCUMENTS/STIL.txt", rightsCatalogMaxUpload)
				if e == nil && !bytes.Contains(b[:min(len(b), 8192)], []byte("STIL")) {
					e = errors.New("ответ зеркала не является STIL.txt")
				}
			} else if id == "scene" {
				c := archiveClient()
				c.Timeout = 10 * time.Minute
				b, e = archiveGet(ctx, c, sceneIndexURL, rightsCatalogMaxUpload)
			} else {
				b, e = downloadSNDHIndex(ctx)
			}
			if e != nil {
				a.setCatalogJob(rightsCatalogJob{State: "failed", Provider: id, Error: "Не удалось скачать каталог: " + e.Error()})
				return
			}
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

func officialCatalogKind(id, kind string) bool {
	return id == "modland" && kind == "modland" || id == "sndh" && kind == "sndh-zip" || id == "demozoo" && kind == "demozoo-sql-gz" || id == "scene" && kind == "scene-list" || id == "hvsc" && kind == "stil"
}

// Download the large dump to a private temporary file, not RAM. No SQL
// statements are executed. The temporary file is removed after parsing.
func downloadDemozooDump(ctx context.Context) (*os.File, error) {
	c := archiveClient()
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
	if resp.ContentLength > demozooDumpMax {
		return nil, errors.New("дамп превышает 512 МиБ")
	}
	f, e := os.CreateTemp("", "runeamp-demozoo-*.sql.gz")
	if e != nil {
		return nil, e
	}
	n, e := io.Copy(f, io.LimitReader(resp.Body, demozooDumpMax+1))
	if e != nil || n > demozooDumpMax || n == 0 || resp.ContentLength >= 0 && n != resp.ContentLength {
		f.Close()
		os.Remove(f.Name())
		return nil, errors.New("неполная загрузка дампа или превышен лимит 512 МиБ")
	}
	return f, nil
}
