package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTrackInfoSimpleAccess(t *testing.T) {
	a := setup(t)
	t.Setenv("RUNEAMP_INITIAL_MUSIC_ACCESS", "private")
	if err := a.initSimpleAccess(); err != nil {
		t.Fatal(err)
	}
	if err := a.roots["music"].WriteFile("one.mod", []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.scan(); err != nil {
		t.Fatal(err)
	}
	id := trackID("music", "one.mod")
	call := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/info/"+id, nil)
		r.SetPathValue("id", id)
		w := httptest.NewRecorder()
		a.trackInfo(w, r)
		return w
	}
	if w := call(); w.Code != 404 {
		t.Fatal(w.Code, w.Body.String())
	}
	if _, err := a.db.Exec("UPDATE music_access_config SET visibility='public'"); err != nil {
		t.Fatal(err)
	}
	w := call()
	if w.Code != 200 || !strings.Contains(w.Body.String(), "one.mod") || strings.Contains(w.Body.String(), "license") || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal(w.Code, w.Body.String())
	}
}
