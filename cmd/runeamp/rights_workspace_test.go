package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRightsArchiveCanonicalRedirect(t *testing.T) {
	c := archiveClient()
	calls := 0
	c.Transport = rightsTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		switch r.URL.String() {
		case "https://zxart.ee/eng/authors/m/mark-alexander/heavy-on-the-magick/":
			return &http.Response{StatusCode: 301, Header: http.Header{"Location": {"https://zxart.ee/tune/55791"}}, Body: io.NopCloser(strings.NewReader(""))}, nil
		case "https://zxart.ee/tune/55791":
			return archiveResponse("fixture canonical page"), nil
		}
		t.Fatal("unexpected redirect", r.URL)
		return nil, nil
	})
	b, e := archiveGet(context.Background(), c, "https://zxart.ee/eng/authors/m/mark-alexander/heavy-on-the-magick/", 100)
	if e != nil || string(b) != "fixture canonical page" || calls != 2 {
		t.Fatal(string(b), e, calls)
	}
	for _, dest := range []string{"http://zxart.ee/tune/55791", "https://zxart.ee.evil.test/tune/55791", "https://127.0.0.1/", "https://zxart.ee:8443/tune/55791", "https://user:pass@zxart.ee/tune/55791"} {
		first, _ := http.NewRequest("GET", "https://zxart.ee/old", nil)
		next, _ := http.NewRequest("GET", dest, nil)
		if archiveRedirect(next, []*http.Request{first}) != http.ErrUseLastResponse {
			t.Fatal("unsafe redirect accepted", dest)
		}
	}
	first, _ := http.NewRequest("GET", "https://ftp.modland.com/pub/documents/allmods_md5.zip", nil)
	next, _ := http.NewRequest("GET", "https://modland.com/pub/documents/allmods_md5.zip", nil)
	if e := archiveRedirect(next, []*http.Request{first}); e != nil {
		t.Fatal(e)
	}
	first.Header.Set("Authorization", "Api-Key fixture")
	if e := archiveRedirect(next, []*http.Request{first}); e != http.ErrUseLastResponse {
		t.Fatal("credential redirect")
	}
}
func TestRightsCatalogNetworkDiagnostics(t *testing.T) {
	c := archiveClient()
	c.Transport = rightsTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 403, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	_, e := downloadModlandCatalog(context.Background(), c)
	var he archiveHTTPError
	if !errors.As(e, &he) || he.Code != 403 {
		t.Fatal(e)
	}
	c.Transport = rightsTransport(func(*http.Request) (*http.Response, error) {
		r := archiveResponse("abc")
		r.ContentLength = 100
		return r, nil
	})
	_, e = archiveGet(context.Background(), c, "https://ftp.modland.com/pub/documents/allmods_md5.zip", 10)
	if e == nil || !strings.Contains(e.Error(), "превышает лимит") {
		t.Fatal(e)
	}
	c.Transport = rightsTransport(func(*http.Request) (*http.Response, error) { return nil, context.DeadlineExceeded })
	_, e = archiveGet(context.Background(), c, "https://ftp.modland.com/pub/documents/allmods_md5.zip", 10)
	if e == nil || !strings.Contains(e.Error(), "таймаут") {
		t.Fatal(e)
	}
}
func awaitCatalogJob(t *testing.T, a *App, want string) rightsCatalogJob {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		v := a.catalogJobState()
		if v.State == want {
			// Wait until import releases its operation locks before starting another job.
			if a.rightsSearchMu.TryLock() {
				a.rightsSearchMu.Unlock()
				return v
			}
		}
		if v.State == "failed" && want != "failed" {
			t.Fatal(v)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("job did not finish", a.catalogJobState())
	return rightsCatalogJob{}
}
func TestRightsCatalogBackgroundImport(t *testing.T) {
	a := providerApp(t)
	// Simulate nginx/browser closing the request once accepted.
	ctx, cancel := context.WithCancel(context.Background())
	good := "00002cf7031f0e9444753af14a3f79e1 Protracker/Artist/song.mod\n"
	r := httptest.NewRequest("POST", "/catalog?provider=modland&format=modland", strings.NewReader(good)).WithContext(ctx)
	w := httptest.NewRecorder()
	a.rightsCatalogImport(w, r)
	cancel()
	if w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	var job rightsCatalogJob
	if e := json.Unmarshal(w.Body.Bytes(), &job); e != nil || job.State != "indexing" {
		t.Fatal(job, e)
	}
	if job = awaitCatalogJob(t, a, "done"); job.Count != 1 {
		t.Fatal(job)
	}
	w = httptest.NewRecorder()
	a.rightsCatalogStatus(w, httptest.NewRequest("GET", "/catalog", nil))
	if !strings.Contains(w.Body.String(), "\"state\":\"done\"") {
		t.Fatal(w.Body.String())
	}
	w = httptest.NewRecorder()
	a.rightsCatalogImport(w, httptest.NewRequest("POST", "/catalog?provider=modland&format=modland", strings.NewReader(good+"bad row\n")))
	if w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	if job = awaitCatalogJob(t, a, "failed"); !strings.Contains(job.Error, "строка 2") {
		t.Fatal(job)
	}
	var count int
	if e := a.db.QueryRow("SELECT count FROM rights_catalog_state WHERE provider='modland'").Scan(&count); e != nil || count != 1 {
		t.Fatal(count, e)
	}
	// While a job owns the search lock, other operations return promptly.
	a.rightsSearchMu.Lock()
	w = httptest.NewRecorder()
	a.rightsSearchControl(w, httptest.NewRequest("GET", "/search", nil))
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	w = httptest.NewRecorder()
	a.rightsSearchControl(w, httptest.NewRequest("POST", "/search", strings.NewReader(`{"action":"start"}`)))
	a.rightsSearchMu.Unlock()
	if w.Code != 409 {
		t.Fatal(w.Code)
	}
}
func TestRightsZXIdentityDoesNotFetchHTML(t *testing.T) {
	a := providerApp(t)
	if e := a.initZX(); e != nil {
		t.Fatal(e)
	}
	sha := strings.Repeat("a", 64)
	rec := zxRecord{ID: 1, URL: "https://zxart.ee/tune/55791", Title: "Heavy on the Magick"}
	raw, _ := json.Marshal(rec)
	// use real table fields in the current schema
	if _, e := a.db.Exec("INSERT INTO zxart_catalog(id,record,hash) VALUES(?,?,?)", 1, string(raw), sha); e != nil {
		t.Fatal(e)
	}
	c := archiveClient()
	c.Transport = rightsTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("unexpected ZX-Art HTML request")
		return nil, errors.New("unexpected request")
	})
	h := a.zxArchiveLookup(context.Background(), c, sha)
	if len(h) != 1 || h[0].Status != "identity" || h[0].Exact || h[0].License != "" || h[0].Source != rec.URL {
		t.Fatal(h)
	}
}
