package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRegistrationModesAndModeration(t *testing.T) {
	t.Setenv("RUNEAMP_INITIAL_REGISTRATION_MODE", "open")
	app := setup(t)
	app.db.SetMaxOpenConns(1)
	ac, e := newAccounts(app.db, "admin", "test-admin-password")
	if e != nil {
		t.Fatal(e)
	}
	app.accounts = ac
	if e = app.initRights(); e != nil {
		t.Fatal(e)
	}
	if e = app.initClaims(); e != nil {
		t.Fatal(e)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) { ac.auth(w, r, false) })
	mux.HandleFunc("POST /register", func(w http.ResponseWriter, r *http.Request) { ac.auth(w, r, true) })
	mux.HandleFunc("GET /me", ac.me)
	mux.HandleFunc("GET /registration", ac.registrationInfo)
	mux.HandleFunc("PUT /admin/registration", ac.require("admin", ac.registrationConfig))
	mux.HandleFunc("GET /admin/users", ac.require("admin", ac.users))
	mux.HandleFunc("PATCH /admin/users", ac.require("admin", ac.users))
	mux.HandleFunc("GET /admin/users/summary", ac.require("admin", ac.registrationSummary))
	for _, method := range []string{"GET", "POST", "DELETE"} {
		mux.HandleFunc(method+" /admin/invites", ac.require("admin", ac.invites))
	}
	mux.HandleFunc("POST /claim", app.submitClaim)
	peer := 1
	call := func(method, path, body string, c *http.Cookie, code int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-RuneAmp-Request", "1")
		r.RemoteAddr = fmt.Sprintf("192.0.2.%d:12345", peer)
		peer++
		if c != nil {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		guard(mux, "", "").ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s %s: got %d expected %d: %s", method, path, w.Code, code, w.Body.String())
		}
		return w
	}
	admin := call("POST", "/login", `{"name":"admin","password":"test-admin-password"}`, nil, 200).Result().Cookies()[0]
	reg := func(name, invite string, code int) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(registerInput{Name: name, Password: "fixture-password", Invite: invite})
		return call("POST", "/register", string(raw), nil, code)
	}
	mode := func(m string) { call("PUT", "/admin/registration", fmt.Sprintf(`{"mode":%q}`, m), admin, 200) }
	existing := reg("existing", "", 200).Result().Cookies()[0]
	call("GET", "/admin/users", "", nil, 401)
	call("GET", "/admin/users", "", existing, 403)
	mode("disabled")
	reg("disabled-user", "", 403)
	call("POST", "/login", `{"name":"existing","password":"fixture-password"}`, nil, 200)
	mode("approval")
	w := reg("pending-user", "", 202)
	if len(w.Result().Cookies()) != 0 || !strings.Contains(w.Body.String(), "pending") {
		t.Fatal(w.Body.String())
	}
	call("POST", "/login", `{"name":"pending-user","password":"fixture-password"}`, nil, 403)
	call("GET", "/admin/users?status=pending", "", admin, 200)
	if w := call("GET", "/admin/users/summary", "", admin, 200); !strings.Contains(w.Body.String(), `"pending":1`) {
		t.Fatal(w.Body.String())
	}
	now := time.Now().Add(time.Second)
	if !ac.processRegistrationMail(now, func() error { return errors.New("fixture failure") }) {
		t.Fatal("mail retry")
	}
	if ac.processRegistrationMail(now, func() error { return nil }) {
		t.Fatal("retry backoff bypassed")
	}
	if !ac.processRegistrationMail(now.Add(2*time.Minute), func() error { return nil }) {
		t.Fatal("mail retry did not run")
	}
	action := func(name, verb string, code int) {
		call("PATCH", "/admin/users", fmt.Sprintf(`{"name":%q,"action":%q}`, name, verb), admin, code)
	}
	action("pending-user", "approve", 200)
	action("pending-user", "approve", 409)
	listener := call("POST", "/login", `{"name":"pending-user","password":"fixture-password"}`, nil, 200).Result().Cookies()[0]
	if w := call("GET", "/me", "", listener, 200); !strings.Contains(w.Body.String(), `"role":"listener"`) {
		t.Fatal(w.Body.String())
	}
	action("pending-user", "block", 200)
	if w := call("GET", "/me", "", listener, 200); !strings.Contains(w.Body.String(), `"role":"guest"`) {
		t.Fatal(w.Body.String())
	}
	call("POST", "/login", `{"name":"pending-user","password":"fixture-password"}`, nil, 403)
	action("pending-user", "unblock", 200)
	if w := call("GET", "/me", "", listener, 200); !strings.Contains(w.Body.String(), `"role":"guest"`) {
		t.Fatal("revoked session restored")
	}
	call("POST", "/login", `{"name":"pending-user","password":"fixture-password"}`, nil, 200)
	reg("rejected-user", "", 202)
	action("rejected-user", "reject", 200)
	call("POST", "/login", `{"name":"rejected-user","password":"fixture-password"}`, nil, 403)
	action("rejected-user", "reconsider", 200)
	mode("invite")
	reg("no-invite", "", 403)
	w = call("POST", "/admin/invites", `{"label":"fixture","hours":24}`, admin, 200)
	var v map[string]string
	if e = json.Unmarshal(w.Body.Bytes(), &v); e != nil {
		t.Fatal(e)
	}
	code := v["code"]
	if len(code) != 48 {
		t.Fatal("invalid invite length")
	}
	if w = call("GET", "/admin/invites", "", admin, 200); strings.Contains(w.Body.String(), code) {
		t.Fatal("invite plaintext leaked")
	}
	reg("invited", code, 200)
	reg("reuse", code, 403)
	w = call("POST", "/admin/invites", `{"label":"revoked","hours":1}`, admin, 200)
	if e = json.Unmarshal(w.Body.Bytes(), &v); e != nil {
		t.Fatal(e)
	}
	call("DELETE", "/admin/invites", `{"id":2}`, admin, 200)
	reg("revoked-invite", v["code"], 403)
	if e = ac.initRegistration(); e != nil {
		t.Fatal(e)
	}
	if m, e := ac.registrationMode(); e != nil || m != "invite" {
		t.Fatal(m, e)
	}
	mode("disabled")
	// Disabling registration must not disable anonymous copyright complaints.
	if e = app.roots["music"].WriteFile("test.mp3", []byte("fixture"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = app.scan(); e != nil {
		t.Fatal(e)
	}
	id := trackID("music", "test.mp3")
	call("POST", "/claim", fmt.Sprintf(`{"trackId":%q,"contact":"author@example.test","reason":"Test documentation"}`, id), nil, 200)
}
func TestRegistrationRateAndHoneypot(t *testing.T) {
	app := setup(t)
	ac, e := newAccounts(app.db, "admin", "fixture")
	if e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 6; i++ {
		r := httptest.NewRequest("POST", "/register", strings.NewReader(`{"name":"robot","password":"fixture-password","website":"spam"}`))
		r.RemoteAddr = "192.0.2.1:12345"
		r.Header.Set("X-Forwarded-For", fmt.Sprintf("198.51.100.%d", i))
		w := httptest.NewRecorder()
		ac.auth(w, r, true)
		want := 400
		if i == 5 {
			want = 429
		}
		if w.Code != want {
			t.Fatal(i, w.Code, w.Body.String())
		}
	}
	var count int
	if e = app.db.QueryRow("SELECT count(*) FROM listeners").Scan(&count); e != nil || count != 0 {
		t.Fatal(count, e)
	}
	// Independent login budget is not exhausted by registration requests.
	if !ac.allowAttempt() {
		t.Fatal("registration blocked login budget")
	}
}
func TestRegistrationMigratesExistingListeners(t *testing.T) {
	app := setup(t)
	if _, e := app.db.Exec("CREATE TABLE listeners(name TEXT PRIMARY KEY COLLATE NOCASE,salt BLOB NOT NULL,hash BLOB NOT NULL)"); e != nil {
		t.Fatal(e)
	}
	salt := make([]byte, 16)
	if _, e := app.db.Exec("INSERT INTO listeners VALUES(?,?,?)", "existing", salt, key("fixture-password", salt)); e != nil {
		t.Fatal(e)
	}
	ac, e := newAccounts(app.db, "admin", "fixture")
	if e != nil {
		t.Fatal(e)
	}
	r := httptest.NewRequest("POST", "/login", strings.NewReader(`{"name":"existing","password":"fixture-password"}`))
	w := httptest.NewRecorder()
	ac.auth(w, r, false)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
}
