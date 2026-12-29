package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRegistrationCaptchaAPICases(t *testing.T) {
	app := setup(t)
	app.db.SetMaxOpenConns(1)
	ac, e := newAccounts(app.db, "admin", "fixture")
	if e != nil {
		t.Fatal(e)
	}
	w := httptest.NewRecorder()
	ac.registrationConfig(w, httptest.NewRequest("PUT", "/config", strings.NewReader(`{"mode":"open","captcha":true}`)))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/register", func(w http.ResponseWriter, r *http.Request) { ac.auth(w, r, true) })
	mux.HandleFunc("POST /api/login", func(w http.ResponseWriter, r *http.Request) { ac.auth(w, r, false) })
	mux.HandleFunc("POST /api/registration/challenge", ac.issueCaptcha)
	mux.HandleFunc("GET /api/registration/challenge/{id}/{kind}", ac.captchaMedia)
	h := guard(mux, "", "")
	peer := 1
	call := func(method, path, body string, code int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-RuneAmp-Request", "1")
		r.RemoteAddr = fmt.Sprintf("198.51.100.%d:12345", peer)
		peer++
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s %s: got %d expected %d: %s", method, path, w.Code, code, w.Body.String())
		}
		return w
	}
	issue := func() (string, string) {
		t.Helper()
		w := call("POST", "/api/registration/challenge", "", 200)
		var v map[string]string
		if e := json.Unmarshal(w.Body.Bytes(), &v); e != nil || len(v["id"]) != 48 {
			t.Fatal(e, w.Body.String())
		}
		ac.captchaMu.Lock()
		answer := ac.captchas[v["id"]].Digits
		ac.captchaMu.Unlock()
		if len(answer) != 6 {
			t.Fatal("missing challenge")
		}
		return v["id"], answer
	}
	register := func(name, id, answer string, code int) *httptest.ResponseRecorder {
		t.Helper()
		body, _ := json.Marshal(registerInput{Name: name, Password: "fixture-password", CaptchaID: id, CaptchaAnswer: answer})
		return call("POST", "/api/register", string(body), code)
	}
	count := func() int {
		t.Helper()
		var n int
		if e := app.db.QueryRow("SELECT count(*) FROM listeners").Scan(&n); e != nil {
			t.Fatal(e)
		}
		return n
	}
	register("cap-missing", "", "", 400)
	if count() != 0 {
		t.Fatal("missing CAPTCHA created an account")
	}
	id, answer := issue()
	register("cap-empty", id, "", 400)
	register("cap-empty-replay", id, answer, 400)
	if count() != 0 {
		t.Fatal("empty CAPTCHA or replay created an account")
	}
	register("cap-no-id", "", answer, 400)
	id, answer = issue()
	register("cap-wrong", id, "xxxxxx", 400)
	if count() != 0 {
		t.Fatal("wrong CAPTCHA created an account")
	}
	id, answer = issue()
	ac.captchaMu.Lock()
	v := ac.captchas[id]
	v.Until = time.Now().Add(-time.Minute)
	ac.captchas[id] = v
	ac.captchaMu.Unlock()
	register("cap-expired", id, answer, 400)
	if count() != 0 {
		t.Fatal("expired CAPTCHA created an account")
	}
	id, answer = issue()
	register("cap-valid", id, answer, 200)
	if count() != 1 {
		t.Fatal("valid CAPTCHA did not create account")
	}
	register("cap-reused", id, answer, 400)
	if count() != 1 {
		t.Fatal("reused CAPTCHA created an account")
	}
	call("POST", "/api/login", `{"name":"cap-valid","password":"fixture-password"}`, 200)
	if count() != 1 {
		t.Fatal("login CAPTCHA check should not be required")
	}
}
