package main

import (
	"net/http/httptest"
	"testing"
)

func TestMediaAYSizeLimit(t *testing.T) {
	a := setup(t)
	for _, format := range []string{"ym", "vtx", "psg", "ts", "pt3", "asc"} {
		name := "large." + format
		limit := aySizeLimit(format)
		if e := a.roots["music"].WriteFile(name, make([]byte, int(limit)), 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e := a.scan(); e != nil {
		t.Fatal(e)
	}
	for _, format := range []string{"ym", "vtx", "psg", "ts", "pt3", "asc"} {
		name := "large." + format
		id := trackID("music", name)
		req := httptest.NewRequest("GET", "/api/media/"+id, nil)
		req.SetPathValue("id", id)
		req.Header.Set("Range", "bytes=0-31")
		w := httptest.NewRecorder()
		a.media(w, req)
		if w.Code != 206 || w.Body.Len() != 32 {
			t.Fatalf("%s: %d", format, w.Code)
		}
		if e := a.roots["music"].WriteFile(name, make([]byte, int(aySizeLimit(format)+1)), 0600); e != nil {
			t.Fatal(e)
		}
		w = httptest.NewRecorder()
		a.media(w, req)
		if w.Code != 400 {
			t.Fatalf("%s oversize: %d", format, w.Code)
		}
	}
}
