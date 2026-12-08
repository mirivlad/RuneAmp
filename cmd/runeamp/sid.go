package main

import "strconv"

func sidSeconds() int {
	n, e := strconv.Atoi(env("RUNEAMP_SID_SECONDS", "180"))
	if e != nil || n < 1 || n > 1800 {
		return 180
	}
	return n
}
