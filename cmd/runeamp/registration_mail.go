package main

import (
	"log"
	"os"
	"time"
)

func registrationNotifyEnabled() bool { return os.Getenv("RUNEAMP_REGISTRATION_NOTIFY") == "1" }
func (a *Accounts) processRegistrationMail(now time.Time, send func() error) bool {
	var name string
	var attempts int
	e := a.db.QueryRow("SELECT m.name,m.attempts FROM registration_mail m JOIN listener_state s ON s.name=m.name WHERE s.status='pending' AND m.sent=0 AND m.next_attempt<=? ORDER BY m.next_attempt,m.name LIMIT 1", now.Unix()).Scan(&name, &attempts)
	if e != nil {
		return false
	}
	if e = send(); e == nil {
		_, e = a.db.Exec("UPDATE registration_mail SET sent=? WHERE name=?", now.Unix(), name)
	} else {
		delay := time.Minute * time.Duration(1<<min(attempts, 8))
		_, e = a.db.Exec("UPDATE registration_mail SET attempts=attempts+1,next_attempt=? WHERE name=?", now.Add(delay).Unix(), name)
		log.Print("RuneAmp registration: notification failed; retry scheduled")
	}
	return e == nil
}
func (a *Accounts) startRegistrationMail() {
	if !registrationNotifyEnabled() {
		return
	}
	c := rightsMailConfig()
	if !c.enabled() || c.validate() != nil {
		log.Print("RuneAmp registration: SMTP not configured; notifications disabled")
		return
	}
	go func() {
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		for {
			if a.processRegistrationMail(time.Now(), func() error {
				return c.sendNotice("RuneAmp registration request", "A listener registration request is awaiting review. Open /admin?tab=users.")
			}) {
				time.Sleep(15 * time.Second)
				continue
			}
			<-tick.C
		}
	}()
}
