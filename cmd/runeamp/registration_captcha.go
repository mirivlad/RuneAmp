package main

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"time"

	"github.com/dchest/captcha"
)

type registrationCaptcha struct {
	Digits       string
	Until        time.Time
	Image, Audio []byte
}

func (a *Accounts) issueCaptcha(w http.ResponseWriter, r *http.Request) {
	cfg, e := a.registrationOptions()
	if e != nil {
		fail(w, 500, "Ошибка регистрации")
		return
	}
	if !cfg.Captcha || cfg.Mode == "disabled" {
		fail(w, 404, "Проверка отключена")
		return
	}
	a.captchaMu.Lock()
	defer a.captchaMu.Unlock()
	now := time.Now()
	if now.After(a.captchaWindow) {
		a.captchaWindow = now.Add(time.Minute)
		a.captchaIssued = 0
	}
	if a.captchas == nil {
		a.captchas = map[string]registrationCaptcha{}
	}
	for id, c := range a.captchas {
		if !now.Before(c.Until) {
			delete(a.captchas, id)
		}
	}
	if len(a.captchas) >= 100 || a.captchaIssued >= 20 {
		fail(w, 429, "Слишком много проверок; попробуйте позже")
		return
	}
	a.captchaIssued++
	raw := make([]byte, 24)
	if _, e = rand.Read(raw); e != nil {
		fail(w, 500, "Ошибка проверки")
		return
	}
	id := hex.EncodeToString(raw)
	digits := captcha.RandomDigits(6)
	var image, audio bytes.Buffer
	if _, e = captcha.NewImage(id, digits, 240, 80).WriteTo(&image); e != nil {
		fail(w, 500, "Ошибка проверки")
		return
	}
	if _, e = captcha.NewAudio(id, digits, "ru").WriteTo(&audio); e != nil {
		fail(w, 500, "Ошибка проверки")
		return
	}
	answer := make([]byte, len(digits))
	for i, v := range digits {
		answer[i] = '0' + v
	}
	a.captchas[id] = registrationCaptcha{Digits: string(answer), Until: now.Add(5 * time.Minute), Image: image.Bytes(), Audio: audio.Bytes()}
	respond(w, map[string]string{"id": id})
}
func (a *Accounts) captchaMedia(w http.ResponseWriter, r *http.Request) {
	a.captchaMu.Lock()
	c, ok := a.captchas[r.PathValue("id")]
	a.captchaMu.Unlock()
	if !ok || !time.Now().Before(c.Until) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	switch r.PathValue("kind") {
	case "image":
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(c.Image)
	case "audio":
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write(c.Audio)
	default:
		http.NotFound(w, r)
	}
}
func (a *Accounts) checkCaptcha(id, answer string) bool {
	a.captchaMu.Lock()
	defer a.captchaMu.Unlock()
	c, ok := a.captchas[id]
	delete(a.captchas, id)
	if id == "" || answer == "" || !ok {
		return false
	}
	return time.Now().Before(c.Until) && subtle.ConstantTimeCompare([]byte(c.Digits), []byte(answer)) == 1
}
