package main

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBotbCardLicenseAndSession(t *testing.T) {
	file := filepath.Join(t.TempDir(), "cookie")
	if err := os.WriteFile(file, []byte("session=test-secret"), 0600); err != nil {
		t.Fatal(err)
	}
	tr := Track{Format: "nsf", Name: "ffipls.nsf", Path: "ffipls.nsf", Metadata: Metadata{Title: "ffipls", Author: "HertzDevil"}}
	t.Setenv("RUNEAMP_BOTB_COOKIE_FILE", file)
	calls := 0
	c := &http.Client{Transport: rightsTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		switch calls {
		case 1:
			if r.Header.Get("Cookie") != "" {
				t.Fatal("API received session cookie")
			}
			return archiveResponse(`[{"id":"12345","title":"ffipls.nsf","format_token":"nsf","authors_display":"HertzDevil","profile_url":"https://battleofthebits.com/arena/Entry/ffipls.nsf/12345/"}]`), nil
		case 2:
			if r.Header.Get("Cookie") != "session=test-secret" {
				t.Fatal("card did not receive cookie")
			}
			return archiveResponse(`<div id="entry_stats"><a rel="license" href="https://creativecommons.org/licenses/by-nc-sa/3.0/" title="Creative Commons Attribution NonCommerical ShareAlike License"><img alt="Creative Commons License"></a></div>`), nil
		}
		t.Fatal("unexpected request")
		return nil, nil
	})}
	hints := botbRightsLookup(context.Background(), c, tr)
	if len(hints) != 1 || hints[0].Status != "review" || hints[0].License != "CC-BY-NC-SA-3.0" || hints[0].Exact {
		t.Fatal(hints)
	}
	if _, ok := automaticRight(tr, nil, hints); ok {
		t.Fatal("metadata match must not grant rights")
	}
}

func TestBotbCardRejectsUnsafeEvidence(t *testing.T) {
	file := filepath.Join(t.TempDir(), "cookie")
	if err := os.WriteFile(file, []byte("session=test-secret"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, html string
		code       int
	}{
		{"wrong-section", `<div id="comments"><a rel="license" href="https://creativecommons.org/licenses/by-nc-sa/3.0/"></a></div>`, 200},
		{"conflict", `<div id="entry_stats"><a rel="license" href="https://creativecommons.org/licenses/by-nc-sa/3.0/"></a><a rel="license" href="https://creativecommons.org/licenses/by/4.0/"></a></div>`, 200},
		{"login", `Please login`, 403},
		{"redirect", ``, 302},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			c := &http.Client{Transport: rightsTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				resp := archiveResponse(tc.html)
				resp.StatusCode = tc.code
				if tc.code == 302 {
					resp.Header.Set("Location", "https://evil.example/")
				}
				return resp, nil
			})}
			_, err := botbCardLicense(context.Background(), c, "https://battleofthebits.com/arena/Entry/ffipls.nsf/12345/", file)
			if err == nil || calls != 1 || strings.Contains(err.Error(), "test-secret") {
				t.Fatal(err, calls)
			}
		})
	}
	c := &http.Client{Transport: rightsTransport(func(r *http.Request) (*http.Response, error) {
		t.Fatal("unsafe URL reached transport")
		return nil, io.EOF
	})}
	for _, u := range []string{"https://evil.example/arena/Entry/x/1/", "https://battleofthebits.com/arena/Entry/../../player/1/", "http://battleofthebits.com/arena/Entry/x/1/"} {
		if _, err := botbCardLicense(context.Background(), c, u, file); err == nil {
			t.Fatal(u)
		}
	}
}

func TestBotbRequestThrottleShared(t *testing.T) {
	if rightsRequestGap("battleofthebits.com", "/arena/Entry/x/1/") != 10*time.Second {
		t.Fatal("BotB interval must be 10 seconds")
	}
	if searchArchiveClient().Transport != searchArchiveClient().Transport {
		t.Fatal("searches must share the same per-host throttle")
	}
}
