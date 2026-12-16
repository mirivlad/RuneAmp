package main

import (
	"os"
	"testing"
)

func TestSMTPConfigurationCompatibility(t *testing.T) {
	old, ok := os.LookupEnv("RUNEAMP_SMTP_ADDR")
	os.Unsetenv("RUNEAMP_SMTP_ADDR")
	t.Cleanup(func() {
		if ok {
			os.Setenv("RUNEAMP_SMTP_ADDR", old)
		} else {
			os.Unsetenv("RUNEAMP_SMTP_ADDR")
		}
	})
	t.Setenv("RUNEAMP_RIGHTS_SMTP_ADDR", "legacy.example:587")
	if c := mailConfig(); c.Addr != "legacy.example:587" {
		t.Fatal(c.Addr)
	}
	t.Setenv("RUNEAMP_SMTP_ADDR", "new.example:587")
	if c := mailConfig(); c.Addr != "new.example:587" {
		t.Fatal(c.Addr)
	}
}
