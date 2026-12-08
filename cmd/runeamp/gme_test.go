package main

import "testing"

func TestGMEDurationLimit(t *testing.T) {
	for input, want := range map[string]string{
		"43.720000\n": "43.720000", "0.025": "0.025000", "3600": "1800.000000",
		"N/A": "1800", "NaN": "1800", "+Inf": "1800", "0": "1800", "-1": "1800", "": "1800",
	} {
		if got := gmeDurationLimit(input); got != want {
			t.Errorf("%q => %q; want %q", input, got, want)
		}
	}
}
