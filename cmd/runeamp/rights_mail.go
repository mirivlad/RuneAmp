package main

import (
	"crypto/tls"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"os"
	"strings"
	"time"
)

type rightsSMTP struct{ Addr, From, To, User, Password, Mode string }

func rightsMailConfig() rightsSMTP {
	return rightsSMTP{
		Addr: os.Getenv("RUNEAMP_RIGHTS_SMTP_ADDR"), From: os.Getenv("RUNEAMP_RIGHTS_SMTP_FROM"), To: os.Getenv("RUNEAMP_RIGHTS_SMTP_TO"), User: os.Getenv("RUNEAMP_RIGHTS_SMTP_USER"), Password: os.Getenv("RUNEAMP_RIGHTS_SMTP_PASSWORD"), Mode: env("RUNEAMP_RIGHTS_SMTP_MODE", "starttls"),
	}
}
func (c rightsSMTP) enabled() bool { return c.Addr != "" }
func (c rightsSMTP) validate() error {
	if _, _, e := net.SplitHostPort(c.Addr); e != nil {
		return fmt.Errorf("invalid SMTP host:port")
	}
	if c.Mode != "starttls" && c.Mode != "tls" {
		return fmt.Errorf("invalid SMTP TLS mode")
	}
	for _, v := range []string{c.From, c.To} {
		a, e := mail.ParseAddress(v)
		if e != nil || a.Address != v || strings.ContainsAny(v, "\r\n") {
			return fmt.Errorf("invalid SMTP address")
		}
	}
	if (c.User == "") != (c.Password == "") {
		return fmt.Errorf("SMTP user/password must both be set")
	}
	return nil
}
func (c rightsSMTP) send(id int64) error {
	return c.sendNotice(fmt.Sprintf("RuneAmp copyright claim #%d", id), fmt.Sprintf("A copyright claim is awaiting review. Open /admin?tab=claims (claim #%d).", id))
}
func (c rightsSMTP) sendNotice(subject, message string) error {
	if e := c.validate(); e != nil {
		return e
	}
	host, _, _ := net.SplitHostPort(c.Addr)
	cfg := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	dial := &net.Dialer{Timeout: 10 * time.Second}
	var conn net.Conn
	var e error
	if c.Mode == "tls" {
		conn, e = tls.DialWithDialer(dial, "tcp", c.Addr, cfg)
	} else {
		conn, e = dial.Dial("tcp", c.Addr)
	}
	if e != nil {
		return e
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	client, e := smtp.NewClient(conn, host)
	if e != nil {
		return e
	}
	defer client.Close()
	if c.Mode == "starttls" {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return fmt.Errorf("SMTP STARTTLS unavailable")
		}
		if e = client.StartTLS(cfg); e != nil {
			return e
		}
	}
	if c.User != "" {
		if e = client.Auth(smtp.PlainAuth("", c.User, c.Password, host)); e != nil {
			return e
		}
	}
	if e = client.Mail(c.From); e != nil {
		return e
	}
	if e = client.Rcpt(c.To); e != nil {
		return e
	}
	w, e := client.Data()
	if e != nil {
		return e
	}
	// No claimant-supplied content, personal data or credentials in email.
	body := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n%s\r\n", c.From, c.To, subject, time.Now().Format(time.RFC1123Z), message)
	if _, e = w.Write([]byte(body)); e != nil {
		_ = w.Close()
		return e
	}
	if e = w.Close(); e != nil {
		return e
	}
	return client.Quit()
}
func (a *App) wakeRightsMail() {
	if a.rightsMailWake != nil {
		select {
		case a.rightsMailWake <- struct{}{}:
		default:
		}
	}
}
func (a *App) processRightsMail(now time.Time, send func(int64) error) bool {
	var id int64
	var attempts int
	e := a.db.QueryRow("SELECT m.claim_id,m.attempts FROM rights_mail m JOIN rights_claims c ON c.id=m.claim_id WHERE m.sent=0 AND m.next_attempt<=? AND c.state='pending' ORDER BY m.claim_id LIMIT 1", now.Unix()).Scan(&id, &attempts)
	if e != nil {
		return false
	}
	if e = send(id); e == nil {
		_, e = a.db.Exec("UPDATE rights_mail SET sent=? WHERE claim_id=?", now.Unix(), id)
	} else {
		delay := time.Minute * time.Duration(1<<min(attempts, 8))
		_, e = a.db.Exec("UPDATE rights_mail SET attempts=attempts+1,next_attempt=? WHERE claim_id=?", now.Add(delay).Unix(), id)
		log.Printf("RuneAmp rights: notification for claim %d failed; retry scheduled", id)
	}
	return e == nil
}
func (a *App) startRightsMail() {
	c := rightsMailConfig()
	if !c.enabled() {
		return
	}
	if e := c.validate(); e != nil {
		log.Print("RuneAmp rights: invalid SMTP configuration; notifications disabled")
		return
	}
	a.rightsMailWake = make(chan struct{}, 1)
	go func() {
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		for {
			if a.processRightsMail(time.Now(), c.send) {
				// One delivery attempt per 15 seconds at most, regardless of submit rate.
				time.Sleep(15 * time.Second)
				continue
			}
			select {
			case <-tick.C:
			case <-a.rightsMailWake:
			}
		}
	}()

}
func (a *App) rightsSummary(w http.ResponseWriter, r *http.Request) {
	var pending, queued, failed int
	e := a.db.QueryRow("SELECT count(*),coalesce(sum(CASE WHEN m.sent=0 THEN 1 ELSE 0 END),0),coalesce(sum(CASE WHEN m.sent=0 AND m.attempts>0 THEN 1 ELSE 0 END),0) FROM rights_claims c LEFT JOIN rights_mail m ON m.claim_id=c.id WHERE c.state='pending'").Scan(&pending, &queued, &failed)
	if e != nil {
		fail(w, 500, "Ошибка БД")
		return
	}
	c := rightsMailConfig()
	respond(w, map[string]any{"pending": pending, "queued": queued, "failed": failed, "smtpEnabled": c.enabled() && c.validate() == nil})
}
