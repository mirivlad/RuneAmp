package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStationCRUDAndVisibility(t *testing.T) {
	a := setup(t)
	if e := a.initStations(); e != nil {
		t.Fatal(e)
	}
	save := func(s Station) *httptest.ResponseRecorder {
		b, _ := json.Marshal(s)
		w := httptest.NewRecorder()
		a.stationSave(w, httptest.NewRequest("PUT", "/api/admin/stations", strings.NewReader(string(b))))
		return w
	}
	list := func(admin bool) []Station {
		w := httptest.NewRecorder()
		a.stationList(admin)(w, httptest.NewRequest("GET", "/api/stations", nil))
		var out []Station
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatal(w.Body.String())
		}
		return out
	}
	s := Station{Name: "ZX", Public: false, Folder: "ZX/Music", Formats: []string{"pt3", "ts"}, Profile: "balanced"}
	w := save(s)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &s) != nil || len(s.ID) != 32 {
		t.Fatal(w.Body.String())
	}
	if len(list(false)) != 0 || len(list(true)) != 1 {
		t.Fatal("hidden leaked")
	}
	s.Public = true
	s.Name = "Updated"
	if w := save(s); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if got := list(false); len(got) != 1 || got[0].Name != "Updated" {
		t.Fatal(got)
	}
	s.Folder = "../escape"
	if w := save(s); w.Code != 400 {
		t.Fatal(w.Body.String())
	}
	s.Folder = ""
	s.Formats = []string{"bogus"}
	if w := save(s); w.Code != 400 {
		t.Fatal(w.Body.String())
	}
	r := httptest.NewRequest("DELETE", "/api/admin/stations/"+s.ID, nil)
	r.SetPathValue("id", s.ID)
	w = httptest.NewRecorder()
	a.stationDelete(w, r)
	if w.Code != 200 || len(list(true)) != 0 {
		t.Fatal(w.Body.String())
	}
}
func TestStationAdminPermissions(t *testing.T) {
	a := setup(t)
	ac, e := newAccounts(a.db, "admin", "admin-secret")
	if e != nil {
		t.Fatal(e)
	}
	for _, h := range []http.HandlerFunc{a.stationSave, a.stationDelete, a.stationList(true)} {
		w := httptest.NewRecorder()
		ac.require("admin", h)(w, httptest.NewRequest("GET", "/api/admin/stations", nil))
		if w.Code != 401 {
			t.Fatal(w.Code)
		}
	}
}
