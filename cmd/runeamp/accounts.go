package main

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	sessionLifetime   = 12 * time.Hour
	rememberLifetime  = 30 * 24 * time.Hour
	loginWindow       = time.Minute
	loginPeerLimit    = 30
	loginFailureLimit = 5
)

type Identity struct {
	Name string `json:"name"`
	Role string `json:"role"`
}
type loginAttempt struct {
	Until time.Time
	Count int
}
type Accounts struct {
	db                   *sql.DB
	admin, password      string
	secure               bool
	trustedProxies       []*net.IPNet
	mu                   sync.Mutex
	loginPeers           map[string]loginAttempt
	loginFailures        map[string]loginAttempt
	slots                chan struct{}
	registrationSlots    chan struct{}
	captchaMu            sync.Mutex
	captchaWindow        time.Time
	captchaIssued        int
	captchas             map[string]registrationCaptcha
	registrationWindow   time.Time
	registrationAttempts int
	registrationPeers    map[string]registrationAttempt
}

func newAccounts(db *sql.DB, admin, pass string) (*Accounts, error) {
	trusted, e := loadTrustedProxies()
	if e != nil {
		return nil, e
	}
	_, e = db.Exec(`CREATE TABLE IF NOT EXISTS listeners(name TEXT PRIMARY KEY COLLATE NOCASE, salt BLOB NOT NULL, hash BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS sessions(token TEXT PRIMARY KEY, name TEXT NOT NULL, role TEXT NOT NULL, expires INTEGER NOT NULL);
 CREATE TABLE IF NOT EXISTS personal_playlists(owner TEXT NOT NULL,name TEXT NOT NULL,ids TEXT NOT NULL,PRIMARY KEY(owner,name));
 CREATE TABLE IF NOT EXISTS admin_credential(id INTEGER PRIMARY KEY CHECK(id=1), name TEXT NOT NULL, salt BLOB NOT NULL, hash BLOB NOT NULL);`)
	a := &Accounts{db: db, admin: admin, password: pass, secure: os.Getenv("RUNEAMP_SECURE_COOKIE") == "1", trustedProxies: trusted, slots: make(chan struct{}, 2), registrationSlots: make(chan struct{}, 1)}
	if e == nil {
		e = a.initRegistration()
	}
	if e == nil {
		e = a.syncAdminCredential()
	}
	return a, e
}

// If the administrator password changes between restarts, revoke all admin sessions.
func (a *Accounts) syncAdminCredential() error {
	if a.password == "" {
		return nil
	}
	var name string
	var salt, stored []byte
	e := a.db.QueryRow("SELECT name,salt,hash FROM admin_credential WHERE id=1").Scan(&name, &salt, &stored)
	if e == sql.ErrNoRows {
		salt = make([]byte, 16)
		if _, e = rand.Read(salt); e != nil {
			return e
		}
		tx, e := a.db.Begin()
		if e != nil {
			return e
		}
		defer tx.Rollback()
		if _, e = tx.Exec("INSERT INTO admin_credential(id,name,salt,hash) VALUES(1,?,?,?)", a.admin, salt, key(a.password, salt)); e != nil {
			return e
		}
		if _, e = tx.Exec("DELETE FROM sessions WHERE role='admin'"); e != nil {
			return e
		}
		return tx.Commit()
	}
	if e != nil {
		return e
	}
	if name == a.admin && subtle.ConstantTimeCompare(key(a.password, salt), stored) == 1 {
		return nil
	}
	newSalt := make([]byte, 16)
	if _, e = rand.Read(newSalt); e != nil {
		return e
	}
	tx, e := a.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.Exec("UPDATE admin_credential SET name=?,salt=?,hash=? WHERE id=1", a.admin, newSalt, key(a.password, newSalt)); e != nil {
		return e
	}
	if _, e = tx.Exec("DELETE FROM sessions WHERE role='admin'"); e != nil {
		return e
	}
	return tx.Commit()
}
func hashToken(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
func (a *Accounts) who(r *http.Request) Identity {
	c, e := r.Cookie("runeamp_session")
	if e != nil || len(c.Value) != 64 {
		return Identity{"", "guest"}
	}
	var i Identity
	e = a.db.QueryRow("SELECT s.name,s.role FROM sessions s LEFT JOIN listener_state l ON l.name=s.name WHERE s.token=? AND s.expires>? AND (s.role='admin' OR (s.role='listener' AND l.status='active'))", hashToken(c.Value), time.Now().Unix()).Scan(&i.Name, &i.Role)
	if e != nil {
		return Identity{"", "guest"}
	}
	if i.Role == "admin" && (a.password == "" || i.Name != a.admin) {
		return Identity{"", "guest"}
	}
	return i
}
func (a *Accounts) setSessionCookie(w http.ResponseWriter, r *http.Request, token string, ttl time.Duration, persistent bool) {
	c := &http.Cookie{Name: "runeamp_session", Value: token, Path: "/", HttpOnly: true, Secure: a.secure || r.TLS != nil, SameSite: http.SameSiteLaxMode}
	if token == "" {
		c.MaxAge = -1
		c.Expires = time.Unix(1, 0)
	} else if persistent {
		c.MaxAge = int(ttl / time.Second)
		c.Expires = time.Now().Add(ttl)
	}
	http.SetCookie(w, c)
}
func (a *Accounts) me(w http.ResponseWriter, r *http.Request) { respond(w, a.who(r)) }

var validName = regexp.MustCompile(`^[a-zA-Z0-9_.-]{3,32}$`)

func key(password string, salt []byte) []byte {
	b, _ := pbkdf2.Key(sha256.New, password, salt, 600000, 32)
	return b
}
func pruneLoginAttempts(m map[string]loginAttempt, now time.Time) {
	for k, v := range m {
		if !now.Before(v.Until) {
			delete(m, k)
		}
	}
}
func (a *Accounts) allowLogin(r *http.Request, user string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	if a.loginPeers == nil {
		a.loginPeers = map[string]loginAttempt{}
	}
	if a.loginFailures == nil {
		a.loginFailures = map[string]loginAttempt{}
	}
	if len(a.loginPeers) > 512 {
		pruneLoginAttempts(a.loginPeers, now)
	}
	if len(a.loginFailures) > 512 {
		pruneLoginAttempts(a.loginFailures, now)
	}
	peer := a.clientAddress(r)
	if len(a.loginPeers) >= 4096 {
		if _, ok := a.loginPeers[peer]; !ok {
			return false
		}
	}
	p := a.loginPeers[peer]
	if !now.Before(p.Until) {
		p = loginAttempt{Until: now.Add(loginWindow)}
	}
	if p.Count >= loginPeerLimit {
		return false
	}
	p.Count++
	a.loginPeers[peer] = p
	f := a.loginFailures[user]
	if !now.Before(f.Until) {
		f = loginAttempt{Until: now.Add(loginWindow)}
	}
	return f.Count < loginFailureLimit
}
func (a *Accounts) loginFailed(user string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.loginFailures == nil {
		a.loginFailures = map[string]loginAttempt{}
	}
	now := time.Now()
	f := a.loginFailures[user]
	if !now.Before(f.Until) {
		f = loginAttempt{Until: now.Add(loginWindow)}
	}
	f.Count++
	a.loginFailures[user] = f
}
func (a *Accounts) loginSucceeded(user string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.loginFailures, user)
}
func (a *Accounts) auth(w http.ResponseWriter, r *http.Request, register bool) {
	if register && !a.allowRegistration(r) {
		fail(w, 429, "Слишком много попыток, попробуйте через минуту")
		return
	}
	slots := a.slots
	if register {
		slots = a.registrationSlots
	}
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	default:
		fail(w, 429, "Попробуйте чуть позже")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var p registerInput
	if json.NewDecoder(r.Body).Decode(&p) != nil || len(p.Password) < 1 || len(p.Password) > 256 || len(p.Name) > 32 {
		fail(w, 400, "Некорректные данные")
		return
	}
	p.Name = strings.TrimSpace(p.Name)
	user := strings.ToLower(p.Name)
	id := Identity{user, "listener"}
	var verifiedSalt, verifiedHash []byte
	if !register && !a.allowLogin(r, user) {
		fail(w, 429, "Слишком много попыток, попробуйте через минуту")
		return
	}
	if register {
		if !a.register(w, r, p, id) {
			return
		}
	} else if strings.EqualFold(p.Name, a.admin) && a.password != "" {
		got, want := sha256.Sum256([]byte(p.Password)), sha256.Sum256([]byte(a.password))
		if subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
			a.loginFailed(user)
			fail(w, 401, "Неверный логин или пароль")
			return
		}
		id = Identity{a.admin, "admin"}
	} else {
		salt := make([]byte, 16)
		expected := make([]byte, 32)
		var status string
		e := a.db.QueryRow("SELECT l.salt,l.hash,s.status FROM listeners l JOIN listener_state s ON s.name=l.name WHERE l.name=?", id.Name).Scan(&salt, &expected, &status)
		got := key(p.Password, salt)
		if subtle.ConstantTimeCompare(got, expected) != 1 || e != nil {
			a.loginFailed(user)
			fail(w, 401, "Неверный логин или пароль")
			return
		}
		if status == "email_pending" {
			fail(w, 403, "Подтвердите адрес электронной почты")
			return
		}
		if status != "active" {
			fail(w, 403, "Аккаунт ожидает подтверждения или заблокирован")
			return
		}
		verifiedSalt, verifiedHash = salt, expected
	}
	a.revoke(r)
	raw := make([]byte, 32)
	if _, e := rand.Read(raw); e != nil {
		fail(w, 500, "Ошибка входа")
		return
	}
	token := hex.EncodeToString(raw)
	ttl := sessionLifetime
	remember := !register && (p.Remember || p.RememberMe != nil && *p.RememberMe)
	if remember {
		ttl = rememberLifetime
	}
	now := time.Now().Unix()
	a.db.Exec("DELETE FROM sessions WHERE expires<=?", now)
	var res sql.Result
	var e error
	if !register && id.Role == "listener" {
		res, e = a.db.Exec("INSERT INTO sessions(token,name,role,expires) SELECT ?,?,?,? WHERE EXISTS(SELECT 1 FROM listeners l JOIN listener_state s ON s.name=l.name WHERE l.name=? AND l.salt=? AND l.hash=? AND s.status='active')", hashToken(token), id.Name, id.Role, now+int64(ttl/time.Second), id.Name, verifiedSalt, verifiedHash)
	} else {
		res, e = a.db.Exec("INSERT INTO sessions(token,name,role,expires) SELECT ?,?,?,? WHERE ?='admin' OR EXISTS(SELECT 1 FROM listener_state WHERE name=? AND status='active')", hashToken(token), id.Name, id.Role, now+int64(ttl/time.Second), id.Role, id.Name)
	}
	if e != nil {
		fail(w, 500, "Ошибка входа")
		return
	}
	n, e := res.RowsAffected()
	if e != nil || n != 1 {
		if !register && id.Role == "listener" {
			a.loginFailed(user)
			fail(w, 401, "Неверный логин или пароль")
			return
		}
		fail(w, 403, "Аккаунт недоступен")
		return
	}
	if !register {
		a.loginSucceeded(user)
	}
	a.setSessionCookie(w, r, token, ttl, remember)
	respond(w, id)
}
func (a *Accounts) revoke(r *http.Request) {
	if c, e := r.Cookie("runeamp_session"); e == nil && len(c.Value) == 64 {
		a.db.Exec("DELETE FROM sessions WHERE token=?", hashToken(c.Value))
	}
}
func (a *Accounts) logout(w http.ResponseWriter, r *http.Request) {
	a.revoke(r)
	a.setSessionCookie(w, r, "", 0, false)
	respond(w, Identity{"", "guest"})
}
func (a *Accounts) require(role string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := a.who(r)
		if id.Role == "guest" {
			fail(w, 401, "Войдите в аккаунт")
			return
		}
		if role == "admin" && id.Role != "admin" {
			fail(w, 403, "Требуются права администратора")
			return
		}
		h(w, r)
	}
}
func (a *Accounts) personal(w http.ResponseWriter, r *http.Request) {
	id := a.who(r)
	if id.Role == "guest" {
		fail(w, 401, "Войдите в аккаунт")
		return
	}
	switch r.Method {
	case "GET":
		rows, e := a.db.Query("SELECT name,ids FROM personal_playlists WHERE owner=? ORDER BY name", id.Name)
		if e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		defer rows.Close()
		out := []Playlist{}
		for rows.Next() {
			var p Playlist
			var raw string
			if rows.Scan(&p.Name, &raw) != nil || json.Unmarshal([]byte(raw), &p.IDs) != nil {
				fail(w, 500, "Ошибка БД")
				return
			}
			out = append(out, p)
		}
		if rows.Err() != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		respond(w, out)
	case "PUT":
		r.Body = http.MaxBytesReader(w, r.Body, maxPlaylistBody)
		var p Playlist
		if json.NewDecoder(r.Body).Decode(&p) != nil || strings.TrimSpace(p.Name) == "" || len(p.Name) > 120 {
			fail(w, 400, "Некорректный плейлист")
			return
		}
		for _, v := range p.IDs {
			if !validTrackID(v) {
				fail(w, 400, "Некорректный трек")
				return
			}
		}
		raw, _ := json.Marshal(p.IDs)
		_, e := a.db.Exec("INSERT INTO personal_playlists(owner,name,ids) VALUES(?,?,?) ON CONFLICT(owner,name) DO UPDATE SET ids=excluded.ids", id.Name, p.Name, string(raw))
		if e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		respond(w, p)
	case "DELETE":
		_, e := a.db.Exec("DELETE FROM personal_playlists WHERE owner=? AND name=?", id.Name, r.URL.Query().Get("name"))
		if e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		respond(w, map[string]bool{"ok": true})
	}
}
