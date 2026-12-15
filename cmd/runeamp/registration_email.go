package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"log"
	"net/http"
	"net/mail"
	"strings"
	"time"
)

func validListenerEmail(s string) bool {
	s = strings.TrimSpace(s)
	if len(s) < 3 || len(s) > 254 || strings.ContainsAny(s, "\r\n") {
		return false
	}
	a, e := mail.ParseAddress(s)
	return e == nil && a.Address == s && strings.Contains(s, "@")
}
func emailVerificationAvailable() bool {
	c := rightsMailConfig()
	return c.enabled() && c.validate() == nil
}
func (a *Accounts) verifyEmail(w http.ResponseWriter, r *http.Request) {
	var p struct{ Code string }
	if !readQuery(w, r, &p, 4096) {
		return
	}
	code := strings.TrimSpace(p.Code)
	if len(code) != 48 {
		fail(w, 400, "Код недействителен или просрочен")
		return
	}
	if _, e := hex.DecodeString(code); e != nil {
		fail(w, 400, "Код недействителен или просрочен")
		return
	}
	tx, e := a.db.Begin()
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	var name, status string
	e = tx.QueryRow("SELECT e.name,e.next_status FROM listener_email e JOIN listener_state s ON s.name=e.name WHERE e.token_hash=? AND e.expires>? AND e.verified=0 AND s.status='email_pending'", hashToken(code), now).Scan(&name, &status)
	if e != nil || status != "active" && status != "pending" {
		fail(w, 400, "Код недействителен или просрочен")
		return
	}
	if _, e = tx.Exec("UPDATE listener_email SET verified=?,token_hash='',expires=0 WHERE name=?", now, name); e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	if _, e = tx.Exec("UPDATE listener_state SET status=?,updated=? WHERE name=? AND status='email_pending'", status, now, name); e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	if status == "pending" {
		if _, e = tx.Exec("INSERT OR IGNORE INTO registration_mail(name,next_attempt) VALUES(?,?)", name, now); e != nil {
			fail(w, 500, "Ошибка БД")
			return
		}
	}
	if e = tx.Commit(); e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	respond(w, map[string]string{"status": status})
}
func (a *Accounts) resendEmail(w http.ResponseWriter, r *http.Request) {
	if !a.allowRegistration(r) {
		fail(w, 429, "Слишком много попыток")
		return
	}
	select {
	case a.registrationSlots <- struct{}{}:
		defer func() { <-a.registrationSlots }()
	default:
		fail(w, 429, "Попробуйте позже")
		return
	}
	var p struct{ Name, Password string }
	if !readQuery(w, r, &p, 4096) {
		return
	}
	if len(p.Password) < 1 || len(p.Password) > 256 || !validName.MatchString(strings.TrimSpace(p.Name)) {
		fail(w, 400, "Некорректные данные")
		return
	}
	if !emailVerificationAvailable() {
		fail(w, 503, "Отправка почты недоступна")
		return
	}
	name := strings.ToLower(strings.TrimSpace(p.Name))
	salt := make([]byte, 16)
	expected := make([]byte, 32)
	e := a.db.QueryRow("SELECT l.salt,l.hash FROM listeners l JOIN listener_state s ON s.name=l.name WHERE l.name=? AND s.status='email_pending'", name).Scan(&salt, &expected)
	got := key(p.Password, salt)
	if e != nil || subtle.ConstantTimeCompare(got, expected) != 1 {
		fail(w, 403, "Аккаунт или пароль недействителен")
		return
	}
	now := time.Now().Unix()
	res, e := a.db.Exec("UPDATE listener_email SET next_attempt=?,attempts=0,sent=0,token_hash='',expires=0,last_resend=?,resends=resends+1 WHERE name=? AND verified=0 AND resends<3 AND last_resend<=? AND EXISTS(SELECT 1 FROM listener_state s WHERE s.name=listener_email.name AND s.status='email_pending')", now, now, name, now-600)
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	n, e := res.RowsAffected()
	if e != nil || n != 1 {
		fail(w, 429, "Повторная отправка недоступна (интервал 10 минут, максимум 3 повтора)")
		return
	}
	respond(w, map[string]bool{"ok": true})
}

// Keep only token hashes in SQLite. A new random token is generated for
// each attempt. If SMTP fails, the previous token is superseded on retry.
func (a *Accounts) processEmailVerification(now time.Time, send func(string, string) error) bool {
	var name, address string
	var attempts int
	e := a.db.QueryRow("SELECT e.name,e.address,e.attempts FROM listener_email e JOIN listener_state s ON s.name=e.name WHERE s.status='email_pending' AND e.verified=0 AND e.sent=0 AND e.attempts<5 AND e.next_attempt<=? ORDER BY e.next_attempt,e.name LIMIT 1", now.Unix()).Scan(&name, &address, &attempts)
	if e != nil {
		return false
	}
	raw := make([]byte, 24)
	if _, e = rand.Read(raw); e != nil {
		return false
	}
	token := hex.EncodeToString(raw)
	hash := hashToken(token)
	// Claim the attempt before SMTP (no transaction held during network IO).
	// Count attempts before delivery, so repeated restarts cannot cause a mail storm.
	retry := now.Add(time.Minute * time.Duration(1<<min(attempts, 4))).Unix()
	res, e := a.db.Exec("UPDATE listener_email SET token_hash=?,expires=?,attempts=attempts+1,next_attempt=? WHERE name=? AND verified=0 AND sent=0 AND attempts=? AND next_attempt<=? AND EXISTS(SELECT 1 FROM listener_state s WHERE s.name=listener_email.name AND s.status='email_pending')", hash, now.Add(24*time.Hour).Unix(), retry, name, attempts, now.Unix())
	if e != nil {
		return false
	}
	n, e := res.RowsAffected()
	if e != nil || n != 1 {
		return false
	}
	if e = send(address, token); e != nil {
		log.Print("RuneAmp registration: verification email failed; retry scheduled")
		return true
	}
	_, e = a.db.Exec("UPDATE listener_email SET sent=? WHERE name=? AND token_hash=? AND verified=0", now.Unix(), name, hash)
	return e == nil
}
func (a *Accounts) startEmailVerification() {
	if !emailVerificationAvailable() {
		return
	}
	config := rightsMailConfig()
	go func() {
		tick := time.NewTicker(15 * time.Second)
		defer tick.Stop()
		for {
			if a.processEmailVerification(time.Now(), func(address, code string) error {
				c := config
				c.To = address
				return c.sendNotice("RuneAmp email verification", "Your one-time RuneAmp verification code:\r\n\r\n"+code+"\r\n\r\nEnter this code in the login dialog (Verify email). The code is valid for 24 hours. If you did not request an account, ignore this message.")
			}) {
				time.Sleep(15 * time.Second)
				continue
			}
			<-tick.C
		}
	}()
}
