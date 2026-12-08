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

func TestStationOrderingAndLegacyConfig(t *testing.T) {
	a := setup(t)
	if e := a.initStations(); e != nil {
		t.Fatal(e)
	}
	legacy := Station{ID: strings.Repeat("a", 32), Name: "Legacy custom", Public: true, Profile: "balanced", Formats: []string{"sid"}}
	raw, _ := json.Marshal(legacy)
	if _, e := a.db.Exec("INSERT INTO stations(id,config,public) VALUES(?,?,1)", legacy.ID, string(raw)); e != nil {
		t.Fatal(e)
	}
	s := Station{Name: "C64", Public: true, Profile: "balanced", Family: "chiptune", Platform: "Commodore 64", Art: "SID", Color: "purple", HomeHidden: true, ShowEmpty: true, ThemeSlot: "zx"}
	b, _ := json.Marshal(s)
	w := httptest.NewRecorder()
	a.stationSave(w, httptest.NewRequest("PUT", "/api/admin/stations", strings.NewReader(string(b))))
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &s) != nil || s.Order != 1 {
		t.Fatal(w.Body.String())
	}
	reorder := func(ids []string) int {
		b, _ := json.Marshal(ids)
		w := httptest.NewRecorder()
		a.stationOrder(w, httptest.NewRequest("PUT", "/api/admin/stations/order", strings.NewReader(string(b))))
		return w.Code
	}
	if reorder([]string{s.ID, legacy.ID}) != 200 {
		t.Fatal("order failed")
	}
	if reorder([]string{s.ID, s.ID}) != 400 || reorder([]string{s.ID}) != 409 {
		t.Fatal("invalid order accepted")
	}
	w = httptest.NewRecorder()
	a.stationList(false)(w, httptest.NewRequest("GET", "/api/stations", nil))
	var out []Station
	if json.Unmarshal(w.Body.Bytes(), &out) != nil || len(out) != 2 || out[0].ID != s.ID || !out[0].HomeHidden || !out[0].ShowEmpty || out[1].Name != legacy.Name || out[1].HomeHidden {
		t.Fatal(w.Body.String())
	}
	// Reopening never inserts preset stations.
	if e := a.initStations(); e != nil {
		t.Fatal(e)
	}
	var n int
	a.db.QueryRow("SELECT count(*) FROM stations").Scan(&n)
	if n != 2 {
		t.Fatal(n)
	}
}
func TestFormatCatalogComplete(t *testing.T) {
	w := httptest.NewRecorder()
	formatCatalog(w, httptest.NewRequest("GET", "/api/formats", nil))
	var out []FormatInfo
	if json.Unmarshal(w.Body.Bytes(), &out) != nil || len(out) != len(formats) {
		t.Fatal(w.Body.String())
	}
	for _, f := range out {
		if f.Mode != formats[f.Format] || f.Family == "" {
			t.Fatal(f)
		}
		if f.Format == "sid" && f.Platform != "Commodore 64" {
			t.Fatal(f)
		}
	}
}
