package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"net/http"
)

// Listener self-service password change. Updating the password and revoking
// every listener session happen in one transaction.
func (a *Accounts) changePassword(w http.ResponseWriter, r *http.Request) {
	id := a.who(r)
	if id.Role != "listener" {
		fail(w, 403, "Пароль администратора задаётся переменной RUNEAMP_PASSWORD")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var p struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}
	if json.NewDecoder(r.Body).Decode(&p) != nil || len(p.CurrentPassword) < 1 || len(p.CurrentPassword) > 256 || len(p.NewPassword) < 8 || len(p.NewPassword) > 256 {
		fail(w, 400, "Укажите текущий пароль и новый пароль от 8 до 256 символов")
		return
	}
	attemptKey := "password:" + id.Name
	if !a.allowLogin(r, attemptKey) {
		fail(w, 429, "Слишком много попыток, попробуйте через минуту")
		return
	}
	newSalt := make([]byte, 16)
	if _, e := rand.Read(newSalt); e != nil {
		fail(w, 500, "Ошибка смены пароля")
		return
	}
	newHash := key(p.NewPassword, newSalt)
	tx, e := a.db.Begin()
	if e != nil {
		fail(w, 500, "Ошибка смены пароля")
		return
	}
	defer tx.Rollback()
	var salt, expected []byte
	var status string
	if e = tx.QueryRow("SELECT l.salt,l.hash,s.status FROM listeners l JOIN listener_state s ON s.name=l.name WHERE l.name=?", id.Name).Scan(&salt, &expected, &status); e != nil || status != "active" || subtle.ConstantTimeCompare(key(p.CurrentPassword, salt), expected) != 1 {
		a.loginFailed(attemptKey)
		fail(w, 403, "Неверный текущий пароль")
		return
	}
	res, e := tx.Exec("UPDATE listeners SET salt=?,hash=? WHERE name=? AND salt=? AND hash=?", newSalt, newHash, id.Name, salt, expected)
	if e != nil {
		fail(w, 500, "Ошибка смены пароля")
		return
	}
	n, e := res.RowsAffected()
	if e != nil || n != 1 {
		a.loginFailed(attemptKey)
		fail(w, 403, "Пароль уже изменён; попробуйте снова")
		return
	}
	if _, e = tx.Exec("DELETE FROM sessions WHERE name=? AND role='listener'", id.Name); e != nil {
		fail(w, 500, "Ошибка смены пароля")
		return
	}
	if e = tx.Commit(); e != nil {
		fail(w, 500, "Ошибка смены пароля")
		return
	}
	a.loginSucceeded(attemptKey)
	a.setSessionCookie(w, r, "", 0, false)
	respond(w, map[string]bool{"ok": true})
}
