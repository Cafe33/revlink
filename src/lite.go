package main

import "os"

func (p pair) ticks(t byte) byte {
	if p.light {
		return liteTick
	}
	if os.Getenv("REVLINK_TEST") == "sustain" && (t == 10 || t == 20) {
		return 60
	}
	return t
}
func lightRequested() bool { return os.Getenv("REVLINK_TEST") == "light" }
