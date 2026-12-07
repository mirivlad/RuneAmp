package main

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestShares(t *testing.T) {
	a := setup(t)
	ac, e := newAccounts(a.db, "admin", "admin-secret")
	if e != nil {
		t.Fatal(e)
	}
	if e = a.initSkins(); e != nil {
		t.Fatal(e)
	}
	if e = a.initShares(); e != nil {
		t.Fatal(e)
	}
	track1, _ := makeTrack("music", "one.mp3", 10)
	track2, _ := makeTrack("music", "two.pt3", 10)
	a.tracks[track1.ID] = track1
	a.tracks[track2.ID] = track2
	web := t.TempDir()
	if e = os.WriteFile(filepath.Join(web, "index.html"), []byte("<html><head><title>RuneAmp</title></head><body></body></html>"), 0600); e != nil {
		t.Fatal(e)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/shares", ac.require("listener", a.shareCreate(ac)))
	mux.HandleFunc("GET /api/shares", ac.require("listener", a.shareList(ac)))
	mux.HandleFunc("GET /api/shares/{token}", a.shareGet)
	mux.HandleFunc("GET /api/shares/{token}/skin", a.sharedSkin)
	mux.HandleFunc("DELETE /api/shares/{token}", ac.require("listener", a.shareRevoke(ac)))
	mux.HandleFunc("GET /s/{token}", a.sharePage(web))
	mux.HandleFunc("GET /s/{token}/preview.png", a.shareImage)
	mux.HandleFunc("POST /register", func(w http.ResponseWriter, r *http.Request) { ac.auth(w, r, true) })
	mux.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) { ac.auth(w, r, false) })
	mux.HandleFunc("PUT /personal", ac.personal)
	mux.HandleFunc("PATCH /personal", renamePlaylist(a.db, ac, false))
	mux.HandleFunc("DELETE /personal", ac.personal)
	call := func(method, path, body string, c *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://music.example"+path, strings.NewReader(body))
		r.Header.Set("X-RuneAmp-Request", "1")
		if c != nil {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		guard(mux, "", "").ServeHTTP(w, r)
		return w
	}
	check := func(w *httptest.ResponseRecorder, status int) {
		t.Helper()
		if w.Code != status {
			t.Fatalf("expected %d, got %d: %s", status, w.Code, w.Body.String())
		}
	}
	login := func(path, name, password string) *http.Cookie {
		w := call("POST", path, `{"name":"`+name+`","password":"`+password+`"}`, nil)
		check(w, 200)
		return w.Result().Cookies()[0]
	}
	alice := login("/register", "alice", "password123")
	bob := login("/register", "bob", "password123")
	admin := login("/login", "admin", "admin-secret")
	var preview bytes.Buffer
	_ = png.Encode(&preview, image.NewRGBA(image.Rect(0, 0, 275, 116)))
	request := func(kind, scope, target, skin string, ttl int64) string {
		b, _ := json.Marshal(map[string]any{"kind": kind, "scope": scope, "target": target, "skin": skin, "ttl": ttl, "preview": base64.StdEncoding.EncodeToString(preview.Bytes())})
		return string(b)
	}
	create := func(body string, c *http.Cookie) shareRecord {
		w := call("POST", "/api/shares", body, c)
		check(w, 200)
		var s shareRecord
		if e = json.Unmarshal(w.Body.Bytes(), &s); e != nil {
			t.Fatal(e)
		}
		if !shareTokenPattern.MatchString(s.Token) {
			t.Fatal(s.Token)
		}
		return s
	}
	body := request("track", "", track1.ID, "classic", 86400)
	check(call("POST", "/api/shares", body, nil), 401)
	single := create(body, alice)
	if single.Expires <= time.Now().Unix() {
		t.Fatal(single)
	}
	check(call("POST", "/api/shares", request("track", "", "bad", "classic", 0), alice), 400)
	check(call("POST", "/api/shares", request("track", "", track1.ID, "bad", 0), alice), 400)
	check(call("POST", "/api/shares", request("track", "", track1.ID, "classic", 1), alice), 400)
	check(call("POST", "/api/shares", strings.Replace(body, base64.StdEncoding.EncodeToString(preview.Bytes()), "bad", 1), alice), 400)
	w := call("GET", "/api/shares/"+single.Token, "", nil)
	check(w, 200)
	var v shareView
	_ = json.Unmarshal(w.Body.Bytes(), &v)
	if len(v.Tracks) != 1 || v.Tracks[0].ID != track1.ID || v.Skin != "classic" {
		t.Fatal(v)
	}
	w = call("GET", "/s/"+single.Token, "", nil)
	check(w, 200)
	if !strings.Contains(w.Body.String(), `property="og:title" content="one.mp3"`) || !strings.Contains(w.Body.String(), "https://music.example/s/"+single.Token+"/preview.png") {
		t.Fatal(w.Body.String())
	}
	w = call("GET", "/s/"+single.Token+"/preview.png", "", nil)
	check(w, 200)
	if _, e = png.Decode(w.Body); e != nil {
		t.Fatal(e)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Header())
	}
	check(call("DELETE", "/api/shares/"+single.Token, "", bob), 404)
	if w = call("GET", "/api/shares", "", bob); w.Body.String() != "[]\n" {
		t.Fatal(w.Body.String())
	}
	if w = call("GET", "/api/shares?all=1", "", admin); !strings.Contains(w.Body.String(), single.Token) {
		t.Fatal(w.Body.String())
	}
	name := "Private <&>"
	pl, _ := json.Marshal(Playlist{Name: name, IDs: []string{track2.ID, track1.ID}})
	check(call("PUT", "/personal", string(pl), alice), 200)
	check(call("POST", "/api/shares", request("playlist", "personal", name, "receiver", 0), bob), 404)
	list := create(request("playlist", "personal", name, "receiver", 0), alice)
	w = call("GET", "/api/shares/"+list.Token, "", nil)
	check(w, 200)
	_ = json.Unmarshal(w.Body.Bytes(), &v)
	if len(v.Tracks) != 2 || v.Tracks[0].ID != track2.ID || v.Tracks[1].ID != track1.ID {
		t.Fatal(v)
	}
	w = call("GET", "/s/"+list.Token, "", nil)
	check(w, 200)
	if !strings.Contains(w.Body.String(), "Private &lt;&amp;&gt;") || strings.Contains(w.Body.String(), "Private <&>") {
		t.Fatal(w.Body.String())
	}
	rename, _ := json.Marshal(map[string]string{"oldName": name, "name": "Renamed"})
	check(call("PATCH", "/personal", string(rename), alice), 200)
	w = call("GET", "/api/shares/"+list.Token, "", nil)
	check(w, 200)
	_ = json.Unmarshal(w.Body.Bytes(), &v)
	if v.Title != "Renamed" {
		t.Fatal(v.Title)
	}
	pl, _ = json.Marshal(Playlist{Name: "Renamed", IDs: []string{track1.ID}})
	check(call("PUT", "/personal", string(pl), alice), 200)
	w = call("GET", "/api/shares/"+list.Token, "", nil)
	check(w, 200)
	_ = json.Unmarshal(w.Body.Bytes(), &v)
	if len(v.Tracks) != 1 || v.Tracks[0].ID != track1.ID {
		t.Fatal(v)
	}
	check(call("DELETE", "/personal?name=Renamed", "", alice), 200)
	check(call("GET", "/api/shares/"+list.Token, "", nil), 404)
	check(call("PUT", "/personal", string(pl), alice), 200)
	check(call("GET", "/api/shares/"+list.Token, "", nil), 404)
	if _, e = a.db.Exec("UPDATE shares SET expires=? WHERE token=?", time.Now().Unix()-1, single.Token); e != nil {
		t.Fatal(e)
	}
	check(call("GET", "/s/"+single.Token, "", nil), 404)
	check(call("GET", "/s/"+single.Token+"/preview.png", "", nil), 404)
	check(call("GET", "/api/shares/"+single.Token, "", nil), 404)
	other := create(body, alice)
	check(call("DELETE", "/api/shares/"+other.Token, "", admin), 200)
	check(call("GET", "/api/shares/"+other.Token, "", nil), 404)

	// A valid flat WSZ; unsupported entries must never be published.
	makeArchive := func(extra bool) []byte {
		t.Helper()
		var buf bytes.Buffer
		z := zip.NewWriter(&buf)
		bmp := make([]byte, 54+((275*3+3)&^3)*116)
		copy(bmp, "BM")
		binary.LittleEndian.PutUint32(bmp[2:], uint32(len(bmp)))
		binary.LittleEndian.PutUint32(bmp[10:], 54)
		binary.LittleEndian.PutUint32(bmp[14:], 40)
		binary.LittleEndian.PutUint32(bmp[18:], 275)
		binary.LittleEndian.PutUint32(bmp[22:], 116)
		binary.LittleEndian.PutUint16(bmp[26:], 1)
		binary.LittleEndian.PutUint16(bmp[28:], 24)
		w, err := z.Create("main.bmp")
		if err != nil { t.Fatal(err) }
		if _, err = w.Write(bmp); err != nil { t.Fatal(err) }
		if extra {
			w, err = z.Create("private.txt")
			if err != nil { t.Fatal(err) }
			if _, err = w.Write([]byte("not a skin resource")); err != nil { t.Fatal(err) }
		}
		if err = z.Close(); err != nil { t.Fatal(err) }
		return buf.Bytes()
	}
	archive := makeArchive(false)
	skinRequest := func(track, kind string, b []byte) string {
		p, _ := json.Marshal(map[string]any{"kind":"track", "target":track, "skin":kind, "skinArchive":base64.StdEncoding.EncodeToString(b)})
		return string(p)
	}
	check(call("POST", "/api/shares", skinRequest(track1.ID, "shared", makeArchive(true)), alice), 400)
	check(call("POST", "/api/shares", skinRequest(track1.ID, "shared", []byte("bad")), alice), 400)
	check(call("POST", "/api/shares", skinRequest(track1.ID, "classic", archive), alice), 400)
	x := create(skinRequest(track1.ID, "shared", archive), alice)
	y := create(skinRequest(track2.ID, "shared", archive), alice)
	if x.Expires != 0 || !strings.HasPrefix(x.Skin, "shared:") || x.Skin != y.Skin { t.Fatal(x,y) }
	var n int
	if err := a.db.QueryRow("SELECT count(*) FROM share_skin_archives").Scan(&n); err != nil || n != 1 { t.Fatal(n,err) }
	skinPath := func(s shareRecord) string { return "/api/shares/"+s.Token+"/skin" }
	w = call("GET", skinPath(x), "", nil)
	check(w,200)
	if !bytes.Equal(w.Body.Bytes(),archive) || w.Header().Get("Content-Type") != "application/zip" { t.Fatal("wrong skin archive") }
	check(call("DELETE", "/api/shares/"+x.Token, "", bob), 404)
	check(call("DELETE", "/api/shares/"+x.Token, "", alice), 200)
	check(call("GET", skinPath(x), "", nil), 404)
	check(call("GET", skinPath(y), "", nil), 200)
	check(call("DELETE", "/api/shares/"+y.Token, "", alice), 200)
	check(call("GET", skinPath(y), "", nil), 404)
	if err := a.db.QueryRow("SELECT count(*) FROM share_skin_archives").Scan(&n); err != nil || n != 0 { t.Fatal(n,err) }
}
