package main

import (
	"crypto/rand"
	"encoding/hex"
	"net"
	"net/http"
	"strings"
	"time"
)

type registrationSettings struct {
	Mode string `json:"mode"`
}
type registrationAttempt struct {
	Until time.Time
	Count int
}

func validRegistrationMode(m string) bool {
	return m == "open" || m == "approval" || m == "invite" || m == "disabled"
}
func (a *Accounts) initRegistration() error {
	mode := env("RUNEAMP_INITIAL_REGISTRATION_MODE", "open")
	if !validRegistrationMode(mode) {
		mode = "disabled"
	}
	tx, e := a.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	_, e = tx.Exec(`CREATE TABLE IF NOT EXISTS registration_settings(id INTEGER PRIMARY KEY CHECK(id=1),mode TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS listener_state(name TEXT PRIMARY KEY COLLATE NOCASE,status TEXT NOT NULL,created INTEGER NOT NULL,updated INTEGER NOT NULL);
 CREATE TABLE IF NOT EXISTS registration_invites(id INTEGER PRIMARY KEY AUTOINCREMENT,hash TEXT NOT NULL UNIQUE,label TEXT NOT NULL,created INTEGER NOT NULL,expires INTEGER NOT NULL,used_by TEXT NOT NULL DEFAULT '',revoked INTEGER NOT NULL DEFAULT 0);
 CREATE TABLE IF NOT EXISTS registration_mail(name TEXT PRIMARY KEY,attempts INTEGER NOT NULL DEFAULT 0,next_attempt INTEGER NOT NULL,sent INTEGER NOT NULL DEFAULT 0);
 CREATE INDEX IF NOT EXISTS listener_state_status ON listener_state(status,name);
 INSERT OR IGNORE INTO listener_state(name,status,created,updated) SELECT name,'active',0,0 FROM listeners;`)
	if e != nil {
		return e
	}
	if _, e = tx.Exec("INSERT OR IGNORE INTO registration_settings VALUES(1,?)", mode); e != nil {
		return e
	}
	return tx.Commit()
}
func (a *Accounts) registrationMode() (string, error) {
	var mode string
	e := a.db.QueryRow("SELECT mode FROM registration_settings WHERE id=1").Scan(&mode)
	return mode, e
}
func (a *Accounts) registrationInfo(w http.ResponseWriter, r *http.Request) {
	m, e := a.registrationMode()
	if e != nil {
		fail(w, 500, "Ошибка регистрации")
		return
	}
	respond(w, registrationSettings{Mode: m})
}
func (a *Accounts) registrationConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method == "PUT" {
		var p registrationSettings
		if !readQuery(w, r, &p, 4096) {
			return
		}
		if !validRegistrationMode(p.Mode) {
			fail(w, 400, "Неизвестный режим")
			return
		}
		if _, e := a.db.Exec("UPDATE registration_settings SET mode=? WHERE id=1", p.Mode); e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
	}
	a.registrationInfo(w, r)
}
func (a *Accounts) allowRegistration(r *http.Request) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	if now.After(a.registrationWindow) {
		a.registrationWindow = now.Add(time.Minute)
		a.registrationAttempts = 0
	}
	if a.registrationAttempts >= 15 {
		return false
	}
	// Never trust forwarded addresses supplied by clients. At a reverse
	// proxy this intentionally limits the shared peer; configure nginx too.
	peer, _, e := net.SplitHostPort(r.RemoteAddr)
	if e != nil {
		peer = r.RemoteAddr
	}
	if a.registrationPeers == nil {
		a.registrationPeers = map[string]registrationAttempt{}
	}
	for k, v := range a.registrationPeers {
		if !now.Before(v.Until) {
			delete(a.registrationPeers, k)
		}
	}
	v := a.registrationPeers[peer]
	if v.Count >= 5 {
		return false
	}
	if v.Count == 0 {
		v.Until = now.Add(time.Minute)
	}
	v.Count++
	a.registrationPeers[peer] = v
	a.registrationAttempts++
	return true
}

type registerInput struct {
	Name     string
	Password string
	Invite   string
	Website  string
}

func (a *Accounts) register(w http.ResponseWriter, r *http.Request, p registerInput, id Identity) bool {
	if p.Website != "" {
		fail(w, 400, "Регистрация недоступна")
		return false
	}
	if !validName.MatchString(p.Name) || len(p.Password) < 8 || strings.EqualFold(p.Name, a.admin) || len(p.Invite) > 128 {
		fail(w, 400, "Логин 3–32 символа (латиница, цифры, ._-), пароль от 8 символов")
		return false
	}
	mode, e := a.registrationMode()
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return false
	}
	if mode == "disabled" {
		fail(w, 403, "Регистрация отключена")
		return false
	}
	if mode == "invite" && p.Invite == "" {
		fail(w, 403, "Требуется приглашение")
		return false
	}
	salt := make([]byte, 16)
	if _, e = rand.Read(salt); e != nil {
		fail(w, 500, "Ошибка регистрации")
		return false
	}
	hash := key(p.Password, salt)
	tx, e := a.db.Begin()
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return false
	}
	defer tx.Rollback()
	// Re-read under the transaction so a policy change cannot be bypassed.
	if e = tx.QueryRow("SELECT mode FROM registration_settings WHERE id=1").Scan(&mode); e != nil {
		fail(w, 500, "Ошибка БД")
		return false
	}
	if !validRegistrationMode(mode) || mode == "disabled" {
		fail(w, 403, "Регистрация отключена")
		return false
	}
	now := time.Now().Unix()
	if mode == "invite" {
		res, e := tx.Exec("UPDATE registration_invites SET used_by=? WHERE hash=? AND used_by='' AND revoked=0 AND expires>?", id.Name, hashToken(strings.TrimSpace(p.Invite)), now)
		if e != nil {
			fail(w, 500, "Ошибка регистрации")
			return false
		}
		n, e := res.RowsAffected()
		if e != nil || n != 1 {
			fail(w, 403, "Приглашение недействительно")
			return false
		}
	}
	status := "active"
	if mode == "approval" {
		status = "pending"
	}
	var count int
	if e = tx.QueryRow("SELECT count(*) FROM listeners").Scan(&count); e != nil {
		fail(w, 500, "Ошибка БД")
		return false
	}
	if count >= 10000 {
		fail(w, 409, "Достигнут лимит аккаунтов")
		return false
	}
	if _, e = tx.Exec("INSERT INTO listeners(name,salt,hash) VALUES(?,?,?)", id.Name, salt, hash); e != nil {
		fail(w, 409, "Логин занят или регистрация недоступна")
		return false
	}
	if _, e = tx.Exec("INSERT INTO listener_state(name,status,created,updated) VALUES(?,?,?,?)", id.Name, status, now, now); e != nil {
		fail(w, 500, "Ошибка регистрации")
		return false
	}
	if status == "pending" {
		if _, e = tx.Exec("INSERT INTO registration_mail(name,next_attempt) VALUES(?,?)", id.Name, now); e != nil {
			fail(w, 500, "Ошибка регистрации")
			return false
		}
	}
	if e = tx.Commit(); e != nil {
		fail(w, 500, "Ошибка регистрации")
		return false
	}
	if status == "pending" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		respond(w, map[string]string{"status": "pending", "role": "guest", "name": ""})
		return false
	}
	return true
}

type listenerView struct {
	Name    string `json:"name"`
	Status  string `json:"status"`
	Created int64  `json:"created"`
	Updated int64  `json:"updated"`
}

func (a *Accounts) users(w http.ResponseWriter, r *http.Request) {
	if r.Method == "PATCH" {
		var p struct{ Name, Action string }
		if !readQuery(w, r, &p, 4096) {
			return
		}
		p.Name = strings.ToLower(strings.TrimSpace(p.Name))
		if !validName.MatchString(p.Name) || strings.EqualFold(p.Name, a.admin) {
			fail(w, 400, "Некорректный аккаунт")
			return
		}
		var from, to string
		switch p.Action {
		case "approve":
			from = "pending"
			to = "active"
		case "reject":
			from = "pending"
			to = "rejected"
		case "block":
			from = "active"
			to = "blocked"
		case "unblock":
			from = "blocked"
			to = "active"
		case "reconsider":
			from = "rejected"
			to = "pending"
		default:
			fail(w, 400, "Неизвестное действие")
			return
		}
		tx, e := a.db.Begin()
		if e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		defer tx.Rollback()
		res, e := tx.Exec("UPDATE listener_state SET status=?,updated=? WHERE name=? AND status=?", to, time.Now().Unix(), p.Name, from)
		if e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		n, e := res.RowsAffected()
		if e != nil || n != 1 {
			fail(w, 409, "Состояние аккаунта изменилось")
			return
		}
		if to != "active" {
			if _, e = tx.Exec("DELETE FROM sessions WHERE name=? AND role='listener'", p.Name); e != nil {
				fail(w, 500, "Ошибка БД")
				return
			}
		}
		if e = tx.Commit(); e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		respond(w, map[string]bool{"ok": true})
		return
	}
	status := r.URL.Query().Get("status")
	after := r.URL.Query().Get("after")
	if status != "" && status != "active" && status != "pending" && status != "blocked" && status != "rejected" {
		fail(w, 400, "Неизвестный статус")
		return
	}
	rows, e := a.db.Query("SELECT name,status,created,updated FROM listener_state WHERE (?='' OR status=?) AND name>? ORDER BY name LIMIT 101", status, status, after)
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	defer rows.Close()
	out := []listenerView{}
	for rows.Next() {
		var v listenerView
		if e = rows.Scan(&v.Name, &v.Status, &v.Created, &v.Updated); e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		out = append(out, v)
	}
	if e = rows.Err(); e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	next := ""
	if len(out) > 100 {
		out = out[:100]
		next = out[99].Name
	}
	respond(w, map[string]any{"items": out, "next": next})
}
func (a *Accounts) registrationSummary(w http.ResponseWriter, r *http.Request) {
	var n int
	if e := a.db.QueryRow("SELECT count(*) FROM listener_state WHERE status='pending'").Scan(&n); e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	var queued, failed int
	if e := a.db.QueryRow("SELECT count(*),coalesce(sum(CASE WHEN m.attempts>0 THEN 1 ELSE 0 END),0) FROM registration_mail m JOIN listener_state s ON s.name=m.name WHERE s.status='pending' AND m.sent=0").Scan(&queued, &failed); e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	c := rightsMailConfig()
	respond(w, map[string]any{"pending": n, "queued": queued, "failed": failed, "smtpEnabled": registrationNotifyEnabled() && c.enabled() && c.validate() == nil})
}

type inviteView struct {
	ID      int64  `json:"id"`
	Label   string `json:"label"`
	Created int64  `json:"created"`
	Expires int64  `json:"expires"`
	UsedBy  string `json:"usedBy"`
	Revoked bool   `json:"revoked"`
}

func (a *Accounts) invites(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case "POST":
		var p struct {
			Label string
			Hours int
		}
		if !readQuery(w, r, &p, 4096) {
			return
		}
		p.Label = strings.TrimSpace(p.Label)
		if len(p.Label) > 120 || p.Hours < 1 || p.Hours > 720 {
			fail(w, 400, "Некорректное приглашение")
			return
		}
		raw := make([]byte, 24)
		if _, e := rand.Read(raw); e != nil {
			fail(w, 500, "Ошибка приглашения")
			return
		}
		code := hex.EncodeToString(raw)
		now := time.Now().Unix()
		res, e := a.db.Exec("INSERT INTO registration_invites(hash,label,created,expires) SELECT ?,?,?,? WHERE (SELECT count(*) FROM registration_invites WHERE expires>? AND used_by='' AND revoked=0)<100", hashToken(code), p.Label, now, now+int64(p.Hours)*3600, now)
		if e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		n, e := res.RowsAffected()
		if e != nil || n != 1 {
			fail(w, 409, "Лимит активных приглашений")
			return
		}
		respond(w, map[string]string{"code": code})
		return
	case "DELETE":
		var p struct{ ID int64 }
		if !readQuery(w, r, &p, 4096) {
			return
		}
		res, e := a.db.Exec("UPDATE registration_invites SET revoked=1 WHERE id=? AND used_by='' AND revoked=0", p.ID)
		if e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		n, e := res.RowsAffected()
		if e != nil || n != 1 {
			fail(w, 409, "Приглашение недоступно")
			return
		}
		respond(w, map[string]bool{"ok": true})
		return
	}
	rows, e := a.db.Query("SELECT id,label,created,expires,used_by,revoked FROM registration_invites ORDER BY id DESC LIMIT 200")
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	defer rows.Close()
	out := []inviteView{}
	for rows.Next() {
		var v inviteView
		if e = rows.Scan(&v.ID, &v.Label, &v.Created, &v.Expires, &v.UsedBy, &v.Revoked); e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
		out = append(out, v)
	}
	if e = rows.Err(); e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	respond(w, out)
}
