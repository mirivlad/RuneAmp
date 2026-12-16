package main

import (
	"crypto/tls"
	"fmt"
	"net"
	"net/mail"
	"net/smtp"
	"os"
	"strings"
	"time"
)

type smtpConfig struct{ Addr, From, To, User, Password, Mode string }

func mailConfig() smtpConfig {
	value := func(key string) string {
		if v, ok := os.LookupEnv("RUNEAMP_SMTP_" + key); ok {
			return v
		}
		return os.Getenv("RUNEAMP_RIGHTS_SMTP_" + key)
	}
	mode := value("MODE")
	if mode == "" {
		mode = "starttls"
	}
	return smtpConfig{Addr: value("ADDR"), From: value("FROM"), To: value("TO"), User: value("USER"), Password: value("PASSWORD"), Mode: mode}
}
func (c smtpConfig) enabled() bool { return c.Addr != "" }
func (c smtpConfig) validate() error {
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
func (c smtpConfig) sendNotice(subject, message string) error {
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
	// Send only the notification content supplied by the caller.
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
