package main

import "testing"

func TestMusicAccessAudiencesAndInheritance(t *testing.T) {
	for _, tc := range []struct {
		name, role string
		levels     []string
		want       bool
	}{
		{"admin-private", "admin", []string{"private"}, true},
		{"listener-private", "listener", []string{"private"}, false},
		{"listener-registered", "listener", []string{"registered"}, true},
		{"guest-registered", "guest", []string{"registered"}, false},
		{"guest-public", "guest", []string{"public"}, true},
		{"guest-parent-restricts-child", "guest", []string{"registered", "public"}, false},
		{"listener-private-parent", "listener", []string{"private", "public"}, false},
		{"guest-inherit", "guest", []string{"public", "inherit", "public"}, true},
		{"missing-default", "guest", nil, false},
		{"inherit-default", "guest", []string{"inherit", "public"}, false},
		{"guest-invalid", "guest", []string{"public", "broken"}, false},
		{"unknown-role", "unknown", []string{"public"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := musicAccessAllowed(tc.role, tc.levels...); got != tc.want {
				t.Fatalf("got %v want %v", got, tc.want)
			}
		})
	}
}
