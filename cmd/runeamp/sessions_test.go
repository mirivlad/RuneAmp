package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func authCall(t *testing.T, h http.HandlerFunc, body string, cookie *http.Cookie, peer string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("POST", "/api/auth", strings.NewReader(body))
	r.RemoteAddr = peer
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	h(w, r)
	return w
}

func registerCookie(t *testing.T, ac *Accounts, name, password, peer string) *http.Cookie {
	t.Helper()
	w := authCall(t, func(w http.ResponseWriter, r *http.Request) { ac.auth(w, r, true) }, fmt.Sprintf(`{"name":%q,"password":%q}`, name, password), nil, peer)
	if w.Code != 200 {
		t.Fatalf("register %s: %d %s", name, w.Code, w.Body.String())
	}
	return w.Result().Cookies()[0]
}

func loginCookie(t *testing.T, ac *Accounts, body, peer string, code int) (*http.Cookie, string) {
	t.Helper()
	w := authCall(t, func(w http.ResponseWriter, r *http.Request) { ac.auth(w, r, false) }, body, nil, peer)
	if w.Code != code {
		t.Fatalf("login: got %d expected %d: %s", w.Code, code, w.Body.String())
	}
	if code != 200 {
		return nil, w.Header().Get("Set-Cookie")
	}
	return w.Result().Cookies()[0], w.Header().Get("Set-Cookie")
}

func whoAmI(ac *Accounts, cookie *http.Cookie) Identity {
	r := httptest.NewRequest("GET", "/api/me", nil)
	r.AddCookie(cookie)
	return ac.who(r)
}

func TestLoginSessionsIndependentAndRemember(t *testing.T) {
	app := setup(t)
	app.db.SetMaxOpenConns(1)
	ac, e := newAccounts(app.db, "admin", "admin-secret")
	if e != nil {
		t.Fatal(e)
	}
	reg := registerCookie(t, ac, "alice", "listener-pass", "192.0.2.1:1000")
	logoutReq := httptest.NewRequest("POST", "/api/logout", nil)
	logoutReq.AddCookie(reg)
	ac.logout(httptest.NewRecorder(), logoutReq)

	sessionA, rawA := loginCookie(t, ac, `{"name":"alice","password":"listener-pass"}`, "192.0.2.2:1000", 200)
	if strings.Contains(rawA, "Max-Age") || strings.Contains(rawA, "Expires") {
		t.Fatalf("non-remember cookie must be a session cookie: %s", rawA)
	}
	if !sessionA.HttpOnly || sessionA.SameSite != http.SameSiteLaxMode || sessionA.Path != "/" || len(sessionA.Value) != 64 || sessionA.Value == "listener-pass" {
		t.Fatalf("unsafe session cookie: %+v", sessionA)
	}
	sessionB, rawB := loginCookie(t, ac, `{"name":"alice","password":"listener-pass","remember":true}`, "192.0.2.3:1000", 200)
	if !strings.Contains(rawB, fmt.Sprintf("Max-Age=%d", int(rememberLifetime/time.Second))) || !strings.Contains(rawB, "Expires=") {
		t.Fatalf("remember cookie must be persistent: %s", rawB)
	}
	if sessionB.Value == sessionA.Value || sessionB.Value == "listener-pass" {
		t.Fatal("sessions must use independent random tokens")
	}
	if id := whoAmI(ac, sessionA); id.Role != "listener" || id.Name != "alice" {
		t.Fatal("first session invalid", id)
	}
	if id := whoAmI(ac, sessionB); id.Role != "listener" || id.Name != "alice" {
		t.Fatal("second session invalid", id)
	}
	var storedA, expiresA, expiresB int64
	if e := app.db.QueryRow("SELECT count(*) FROM sessions WHERE token=?", sessionA.Value).Scan(&storedA); e != nil || storedA != 0 {
		t.Fatal("raw session token stored", e, storedA)
	}
	if e := app.db.QueryRow("SELECT expires FROM sessions WHERE token=?", hashToken(sessionA.Value)).Scan(&expiresA); e != nil {
		t.Fatal(e)
	}
	if e := app.db.QueryRow("SELECT expires FROM sessions WHERE token=?", hashToken(sessionB.Value)).Scan(&expiresB); e != nil {
		t.Fatal(e)
	}
	now := time.Now().Unix()
	if expiresA < now+int64(sessionLifetime/time.Second)-60 || expiresA > now+int64(sessionLifetime/time.Second)+60 {
		t.Fatalf("short session expiry mismatch: %d", expiresA)
	}
	if expiresB < now+int64(rememberLifetime/time.Second)-60 || expiresB > now+int64(rememberLifetime/time.Second)+60 {
		t.Fatalf("remember session expiry mismatch: %d", expiresB)
	}
	w := httptest.NewRecorder()
	ac.logout(w, func() *http.Request {
		r := httptest.NewRequest("POST", "/api/logout", nil)
		r.AddCookie(sessionA)
		return r
	}())
	if whoAmI(ac, sessionA).Role != "guest" || whoAmI(ac, sessionB).Role != "listener" {
		t.Fatal("logout must end only the current session")
	}
	// A repeated login on the first browser must not revoke the second one.
	loginCookie(t, ac, `{"name":"alice","password":"listener-pass","remember":true}`, "192.0.2.4:1000", 200)
	if whoAmI(ac, sessionB).Role != "listener" {
		t.Fatal("login on another device revoked active session")
	}
	if _, e := app.db.Exec("UPDATE sessions SET expires=? WHERE token=?", time.Now().Unix()-1, hashToken(sessionB.Value)); e != nil {
		t.Fatal(e)
	}
	if whoAmI(ac, sessionB).Role != "guest" {
		t.Fatal("expired session accepted")
	}
}

func TestLoginRateLimit(t *testing.T) {
	app := setup(t)
	app.db.SetMaxOpenConns(1)
	ac, e := newAccounts(app.db, "admin", "admin-secret")
	if e != nil {
		t.Fatal(e)
	}
	registerCookie(t, ac, "alice", "listener-pass", "192.0.2.10:1000")
	for i := 0; i < loginFailureLimit; i++ {
		loginCookie(t, ac, `{"name":"alice","password":"wrong-pass"}`, "198.51.100.10:1000", 401)
	}
	loginCookie(t, ac, `{"name":"alice","password":"listener-pass"}`, "198.51.100.10:1000", 429)
	loginCookie(t, ac, `{"name":"alice","password":"listener-pass"}`, "198.51.100.11:1000", 429)
	r := httptest.NewRequest("POST", "/api/login", nil)
	r.RemoteAddr = "198.51.100.30:1000"
	for i := 0; i < loginPeerLimit; i++ {
		if !ac.allowLogin(r, fmt.Sprintf("user%d", i)) {
			t.Fatal("peer limit reached too early", i)
		}
	}
	if ac.allowLogin(r, "another") {
		t.Fatal("peer login limit not enforced")
	}
}

func TestPasswordChangeRevokesListenerSessions(t *testing.T) {
	app := setup(t)
	app.db.SetMaxOpenConns(1)
	ac, e := newAccounts(app.db, "admin", "admin-secret")
	if e != nil {
		t.Fatal(e)
	}
	sessionA := registerCookie(t, ac, "alice", "listener-pass", "192.0.2.20:1000")
	sessionB, _ := loginCookie(t, ac, `{"name":"alice","password":"listener-pass","remember":true}`, "192.0.2.21:1000", 200)
	bob := registerCookie(t, ac, "bob", "listener-pass", "192.0.2.22:1000")
	admin, _ := loginCookie(t, ac, `{"name":"admin","password":"admin-secret","remember":true}`, "192.0.2.23:1000", 200)
	change := func(cookie *http.Cookie, body string, code int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("PUT", "/api/account/password", strings.NewReader(body))
		r.RemoteAddr = "192.0.2.24:1000"
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		ac.changePassword(w, r)
		if w.Code != code {
			t.Fatalf("change password: got %d expected %d: %s", w.Code, code, w.Body.String())
		}
		return w
	}
	change(sessionA, `{"currentPassword":"wrong","newPassword":"new-listener-pass"}`, 403)
	change(sessionA, `{"currentPassword":"listener-pass","newPassword":"short"}`, 400)
	if whoAmI(ac, sessionA).Role != "listener" || whoAmI(ac, sessionB).Role != "listener" {
		t.Fatal("failed password change revoked sessions")
	}
	w := change(sessionA, `{"currentPassword":"listener-pass","newPassword":"new-listener-pass"}`, 200)
	if !strings.Contains(w.Header().Get("Set-Cookie"), "Max-Age=0") {
		t.Fatalf("password change must clear cookie: %s", w.Header().Get("Set-Cookie"))
	}
	if whoAmI(ac, sessionA).Role != "guest" || whoAmI(ac, sessionB).Role != "guest" {
		t.Fatal("password change did not revoke all listener sessions")
	}
	if whoAmI(ac, bob).Role != "listener" || whoAmI(ac, admin).Role != "admin" {
		t.Fatal("password change affected another account")
	}
	loginCookie(t, ac, `{"name":"alice","password":"listener-pass"}`, "192.0.2.25:1000", 401)
	loginCookie(t, ac, `{"name":"alice","password":"new-listener-pass"}`, "192.0.2.26:1000", 200)
	// Administrative password is controlled by RUNEAMP_PASSWORD, not this endpoint.
	r := httptest.NewRequest("PUT", "/api/account/password", strings.NewReader(`{"currentPassword":"admin-secret","newPassword":"new-admin-secret"}`))
	r.AddCookie(admin)
	w = httptest.NewRecorder()
	ac.changePassword(w, r)
	if w.Code != 403 {
		t.Fatalf("admin password change via listener endpoint: %d", w.Code)
	}
}

func TestAdminPasswordRotationRevokesAdminSessions(t *testing.T) {
	app := setup(t)
	app.db.SetMaxOpenConns(1)
	ac, e := newAccounts(app.db, "admin", "old-admin-secret")
	if e != nil {
		t.Fatal(e)
	}
	admin, _ := loginCookie(t, ac, `{"name":"admin","password":"old-admin-secret","remember":true}`, "192.0.2.30:1000", 200)
	alice := registerCookie(t, ac, "alice", "listener-pass", "192.0.2.31:1000")
	if whoAmI(ac, admin).Role != "admin" || whoAmI(ac, alice).Role != "listener" {
		t.Fatal("initial sessions invalid")
	}
	rotated, e := newAccounts(app.db, "admin", "new-admin-secret")
	if e != nil {
		t.Fatal(e)
	}
	if whoAmI(rotated, admin).Role != "guest" {
		t.Fatal("old admin session survived password change")
	}
	if whoAmI(rotated, alice).Role != "listener" {
		t.Fatal("admin password change revoked listener session")
	}
	loginCookie(t, rotated, `{"name":"admin","password":"old-admin-secret"}`, "192.0.2.32:1000", 401)
	loginCookie(t, rotated, `{"name":"admin","password":"new-admin-secret"}`, "192.0.2.33:1000", 200)
}

func TestAccountBlockRevokesAllSessions(t *testing.T) {
	app := setup(t)
	app.db.SetMaxOpenConns(1)
	ac, e := newAccounts(app.db, "admin", "admin-secret")
	if e != nil {
		t.Fatal(e)
	}
	sessionA := registerCookie(t, ac, "alice", "listener-pass", "192.0.2.40:1000")
	sessionB, _ := loginCookie(t, ac, `{"name":"alice","password":"listener-pass","remember":true}`, "192.0.2.41:1000", 200)
	admin, _ := loginCookie(t, ac, `{"name":"admin","password":"admin-secret"}`, "192.0.2.42:1000", 200)
	r := httptest.NewRequest("PATCH", "/api/admin/users", strings.NewReader(`{"name":"alice","action":"block"}`))
	r.AddCookie(admin)
	w := httptest.NewRecorder()
	ac.users(w, r)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if whoAmI(ac, sessionA).Role != "guest" || whoAmI(ac, sessionB).Role != "guest" {
		t.Fatal("block did not revoke all sessions")
	}
	if whoAmI(ac, admin).Role != "admin" {
		t.Fatal("block affected admin session")
	}
}
