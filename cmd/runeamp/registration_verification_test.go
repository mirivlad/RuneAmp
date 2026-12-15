package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRegistrationCaptcha(t *testing.T) {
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
	issue := func() (string, string) {
		t.Helper()
		w := httptest.NewRecorder()
		ac.issueCaptcha(w, httptest.NewRequest("POST", "/challenge", nil))
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		var v map[string]string
		if e := json.Unmarshal(w.Body.Bytes(), &v); e != nil {
			t.Fatal(e)
		}
		id := v["id"]
		if len(id) != 48 {
			t.Fatal("invalid ID")
		}
		for _, kind := range []string{"image", "audio"} {
			r := httptest.NewRequest("GET", "/challenge", nil)
			r.SetPathValue("id", id)
			r.SetPathValue("kind", kind)
			w := httptest.NewRecorder()
			ac.captchaMedia(w, r)
			if w.Code != 200 || w.Body.Len() < 100 {
				t.Fatal(kind, w.Code, w.Body.Len())
			}
		}
		ac.captchaMu.Lock()
		answer := ac.captchas[id].Digits
		ac.captchaMu.Unlock()
		return id, answer
	}
	call := func(name, id, answer string, code int) {
		t.Helper()
		p, _ := json.Marshal(registerInput{Name: name, Password: "fixture-password", CaptchaID: id, CaptchaAnswer: answer})
		w := httptest.NewRecorder()
		ac.auth(w, httptest.NewRequest("POST", "/register", strings.NewReader(string(p))), true)
		if w.Code != code {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	call("missing", "", "", 400)
	id, answer := issue()
	call("wrong", id, "abcdef", 400)
	call("replay", id, answer, 400)
	id, answer = issue()
	call("valid", id, answer, 200)
	call("second", id, answer, 400)
	id, answer = issue()
	ac.captchaMu.Lock()
	v := ac.captchas[id]
	v.Until = time.Now().Add(-time.Minute)
	ac.captchas[id] = v
	ac.captchaMu.Unlock()
	if ac.checkCaptcha(id, answer) {
		t.Fatal("expired challenge accepted")
	}
}
func TestRegistrationEmailVerification(t *testing.T) {
	t.Setenv("RUNEAMP_RIGHTS_SMTP_ADDR", "smtp.example.test:587")
	t.Setenv("RUNEAMP_RIGHTS_SMTP_MODE", "starttls")
	t.Setenv("RUNEAMP_RIGHTS_SMTP_FROM", "runeamp@example.test")
	t.Setenv("RUNEAMP_RIGHTS_SMTP_TO", "admin@example.test")
	t.Setenv("RUNEAMP_RIGHTS_SMTP_USER", "")
	t.Setenv("RUNEAMP_RIGHTS_SMTP_PASSWORD", "")
	app := setup(t)
	app.db.SetMaxOpenConns(1)
	ac, e := newAccounts(app.db, "admin", "fixture")
	if e != nil {
		t.Fatal(e)
	}
	mode := func(m string, email bool) {
		w := httptest.NewRecorder()
		ac.registrationConfig(w, httptest.NewRequest("PUT", "/config", strings.NewReader(fmt.Sprintf(`{"mode":%q,"emailVerification":%t}`, m, email))))
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	mode("approval", true)
	peer := 1
	auth := func(name, address string, reg bool, code int) {
		t.Helper()
		p, _ := json.Marshal(registerInput{Name: name, Password: "fixture-password", Email: address})
		r := httptest.NewRequest("POST", "/auth", strings.NewReader(string(p)))
		r.RemoteAddr = fmt.Sprintf("192.0.2.%d:12345", peer)
		peer++
		w := httptest.NewRecorder()
		ac.auth(w, r, reg)
		if w.Code != code {
			t.Fatal(w.Code, w.Body.String())
		}
		if code == 202 && (!strings.Contains(w.Body.String(), "email_pending") || len(w.Result().Cookies()) != 0) {
			t.Fatal(w.Body.String())
		}
	}
	auth("missing", "", true, 400)
	auth("bad", "someone@example.test\r\nBcc: other@example.test", true, 400)
	auth("verify-first", "first@example.test", true, 202)
	auth("verify-first", "", false, 403)
	w := httptest.NewRecorder()
	ac.users(w, httptest.NewRequest("PATCH", "/users", strings.NewReader(`{"name":"verify-first","action":"approve"}`)))
	if w.Code != 409 {
		t.Fatal("unverified account approved", w.Code)
	}
	now := time.Now().Add(time.Second)
	var token string
	if !ac.processEmailVerification(now, func(address, code string) error {
		if address != "first@example.test" {
			t.Fatal(address)
		}
		token = code
		return errors.New("fixture failure")
	}) {
		t.Fatal("failed attempt not recorded")
	}
	if ac.processEmailVerification(now, func(string, string) error { return nil }) {
		t.Fatal("backoff bypassed")
	}
	old := token
	if !ac.processEmailVerification(now.Add(2*time.Minute), func(address, code string) error { token = code; return nil }) {
		t.Fatal("retry not processed")
	}
	if token == old || len(token) != 48 {
		t.Fatal("invalid retry token")
	}
	var hash string
	if e := app.db.QueryRow("SELECT token_hash FROM listener_email WHERE name='verify-first'").Scan(&hash); e != nil || hash != hashToken(token) || hash == token {
		t.Fatal("token storage", e)
	}
	verify := func(code string, status int) {
		t.Helper()
		w := httptest.NewRecorder()
		ac.verifyEmail(w, httptest.NewRequest("POST", "/verify", strings.NewReader(fmt.Sprintf(`{"code":%q}`, code))))
		if w.Code != status {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	verify(old, 400)
	verify(token, 200)
	verify(token, 400)
	auth("verify-first", "", false, 403)
	w = httptest.NewRecorder()
	ac.users(w, httptest.NewRequest("PATCH", "/users", strings.NewReader(`{"name":"verify-first","action":"approve"}`)))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	auth("verify-first", "", false, 200)
	mode("open", true)
	auth("verify-open", "second@example.test", true, 202)
	auth("verify-open", "", false, 403)
	if !ac.processEmailVerification(now.Add(3*time.Minute), func(address, code string) error {
		if address != "second@example.test" {
			t.Fatal(address)
		}
		token = code
		return nil
	}) {
		t.Fatal("not queued")
	}
	verify(token, 200)
	auth("verify-open", "", false, 200)
	mode("open", false)
	auth("legacy", "", true, 200)
}
