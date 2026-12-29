package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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

func TestConcurrentPasswordChangesOnlyOneSucceeds(t *testing.T) {
	app := setup(t)
	app.db.SetMaxOpenConns(1)
	ac, e := newAccounts(app.db, "admin", "admin-secret")
	if e != nil {
		t.Fatal(e)
	}
	cookie := registerCookie(t, ac, "alice", "old-password", "192.0.2.50:1000")
	type changeResult struct {
		code int
		body string
	}
	start := make(chan struct{})
	results := make(chan changeResult, 2)
	var wg sync.WaitGroup
	for _, next := range []string{"new-password-a", "new-password-b"} {
		wg.Add(1)
		go func(next string) {
			defer wg.Done()
			<-start
			r := httptest.NewRequest("PUT", "/api/account/password", strings.NewReader(fmt.Sprintf(`{"currentPassword":"old-password","newPassword":%q}`, next)))
			r.RemoteAddr = "192.0.2.51:1000"
			r.AddCookie(cookie)
			w := httptest.NewRecorder()
			ac.changePassword(w, r)
			results <- changeResult{w.Code, w.Body.String()}
		}(next)
	}
	close(start)
	wg.Wait()
	close(results)
	winner := ""
	for res := range results {
		if res.code == 200 {
			if winner != "" {
				t.Fatal("two concurrent password changes succeeded")
			}
			winner = res.body
		} else if res.code != 403 {
			t.Fatalf("unexpected concurrent password change status: %d %s", res.code, res.body)
		}
	}
	if winner == "" {
		t.Fatal("no concurrent password change succeeded")
	}
	loginCookie(t, ac, `{"name":"alice","password":"old-password"}`, "192.0.2.52:1000", 401)
	var good string
	// Exactly one of the new passwords must be active.
	for _, candidate := range []string{"new-password-a", "new-password-b"} {
		w := authCall(t, func(w http.ResponseWriter, r *http.Request) { ac.auth(w, r, false) }, fmt.Sprintf(`{"name":"alice","password":%q}`, candidate), nil, "192.0.2.53:1000")
		if w.Code == 200 {
			if good != "" {
				t.Fatal("both new passwords became active")
			}
			good = candidate
		} else if w.Code != 401 {
			t.Fatalf("unexpected login status for %s: %d %s", candidate, w.Code, w.Body.String())
		}
	}
	if good == "" {
		t.Fatal("no new password became active")
	}
}

func TestPasswordChangeRevokesConcurrentOldPasswordLogin(t *testing.T) {
	app := setup(t)
	app.db.SetMaxOpenConns(1)
	ac, e := newAccounts(app.db, "admin", "admin-secret")
	if e != nil {
		t.Fatal(e)
	}
	cookie := registerCookie(t, ac, "alice", "old-password", "192.0.2.60:1000")
	sampleSalt := make([]byte, 16)
	started := time.Now()
	_ = key("measure", sampleSalt)
	keyDuration := time.Since(started)
	changeDone := make(chan int, 1)
	go func() {
		r := httptest.NewRequest("PUT", "/api/account/password", strings.NewReader(`{"currentPassword":"old-password","newPassword":"new-password"}`))
		r.RemoteAddr = "192.0.2.61:1000"
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		ac.changePassword(w, r)
		changeDone <- w.Code
	}()
	time.Sleep(keyDuration / 2)
	loginDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		w := authCall(t, func(w http.ResponseWriter, r *http.Request) { ac.auth(w, r, false) }, `{"name":"alice","password":"old-password"}`, nil, "192.0.2.62:1000")
		loginDone <- w
	}()
	if code := <-changeDone; code != 200 {
		t.Fatalf("password change failed: %d", code)
	}
	loginW := <-loginDone
	if loginW.Code == 200 || len(loginW.Result().Cookies()) != 0 {
		t.Fatalf("old password login succeeded during password change: %d %s", loginW.Code, loginW.Body.String())
	}
	var sessions int
	if e := app.db.QueryRow("SELECT count(*) FROM sessions WHERE name='alice' AND role='listener'").Scan(&sessions); e != nil || sessions != 0 {
		t.Fatalf("session survived password change: %d %v", sessions, e)
	}
	loginCookie(t, ac, `{"name":"alice","password":"new-password"}`, "192.0.2.63:1000", 200)
}

func TestAdminCredentialMigrationRevokesLegacyAdminSessions(t *testing.T) {
	app := setup(t)
	app.db.SetMaxOpenConns(1)
	if _, e := app.db.Exec(`CREATE TABLE listeners(name TEXT PRIMARY KEY COLLATE NOCASE, salt BLOB NOT NULL, hash BLOB NOT NULL);
 CREATE TABLE sessions(token TEXT PRIMARY KEY, name TEXT NOT NULL, role TEXT NOT NULL, expires INTEGER NOT NULL);
 CREATE TABLE personal_playlists(owner TEXT NOT NULL,name TEXT NOT NULL,ids TEXT NOT NULL,PRIMARY KEY(owner,name));`); e != nil {
		t.Fatal(e)
	}
	listenerSalt := make([]byte, 16)
	if _, e := app.db.Exec("INSERT INTO listeners(name,salt,hash) VALUES('alice',?,?)", listenerSalt, key("listener-pass", listenerSalt)); e != nil {
		t.Fatal(e)
	}
	expires := time.Now().Add(time.Hour).Unix()
	adminToken := strings.Repeat("a", 64)
	listenerToken := strings.Repeat("b", 64)
	if _, e := app.db.Exec("INSERT INTO sessions(token,name,role,expires) VALUES(?,?,?,?)", hashToken(adminToken), "admin", "admin", expires); e != nil {
		t.Fatal(e)
	}
	if _, e := app.db.Exec("INSERT INTO sessions(token,name,role,expires) VALUES(?,?,?,?)", hashToken(listenerToken), "alice", "listener", expires); e != nil {
		t.Fatal(e)
	}
	ac, e := newAccounts(app.db, "admin", "new-admin-password")
	if e != nil {
		t.Fatal(e)
	}
	adminReq := httptest.NewRequest("GET", "/api/me", nil)
	adminReq.AddCookie(&http.Cookie{Name: "runeamp_session", Value: adminToken})
	if id := ac.who(adminReq); id.Role != "guest" {
		t.Fatal("legacy admin session survived admin_credential migration")
	}
	listenerReq := httptest.NewRequest("GET", "/api/me", nil)
	listenerReq.AddCookie(&http.Cookie{Name: "runeamp_session", Value: listenerToken})
	if id := ac.who(listenerReq); id.Role != "listener" {
		t.Fatal("migration revoked listener session")
	}
	loginCookie(t, ac, `{"name":"admin","password":"new-admin-password"}`, "192.0.2.70:1000", 200)
}

func TestTrustedProxyClientRateLimit(t *testing.T) {
	t.Setenv("RUNEAMP_TRUSTED_PROXIES", "127.0.0.1/32")
	app := setup(t)
	app.db.SetMaxOpenConns(1)
	ac, e := newAccounts(app.db, "admin", "admin-secret")
	if e != nil {
		t.Fatal(e)
	}
	request := func(remote, xff string) *http.Request {
		r := httptest.NewRequest("POST", "/api/login", nil)
		r.RemoteAddr = remote
		if xff != "" {
			r.Header.Set("X-Forwarded-For", xff)
		}
		return r
	}
	proxy := "127.0.0.1:1234"
	for i := 0; i < loginPeerLimit; i++ {
		if !ac.allowLogin(request(proxy, "203.0.113.10"), fmt.Sprintf("a%d", i)) {
			t.Fatal("client A limited early", i)
		}
	}
	if ac.allowLogin(request(proxy, "203.0.113.10"), "a-more") {
		t.Fatal("client A limit not enforced")
	}
	if !ac.allowLogin(request(proxy, "203.0.113.11"), "b0") {
		t.Fatal("client B was blocked by another client behind the same proxy")
	}
	for i := 0; i < loginPeerLimit; i++ {
		spoofed := fmt.Sprintf("198.51.100.%d, 203.0.113.12", i)
		if !ac.allowLogin(request(proxy, spoofed), fmt.Sprintf("c%d", i)) {
			t.Fatal("client C limited early with varying left XFF", i)
		}
	}
	if ac.allowLogin(request(proxy, "198.51.100.99, 203.0.113.12"), "c-more") {
		t.Fatal("spoofed left XFF entries bypassed client C limit")
	}
	if !ac.allowLogin(request(proxy, "203.0.113.13"), "d0") {
		t.Fatal("client D blocked by spoofed left entries")
	}
	// Headers from an untrusted source must be ignored.
	for i := 0; i < loginPeerLimit; i++ {
		if !ac.allowLogin(request("192.0.2.80:4321", fmt.Sprintf("203.0.113.%d", 100+i)), fmt.Sprintf("u%d", i)) {
			t.Fatal("untrusted peer limited early", i)
		}
	}
	if ac.allowLogin(request("192.0.2.80:4321", "203.0.113.200"), "u-more") {
		t.Fatal("untrusted X-Forwarded-For bypassed peer limit")
	}
}
