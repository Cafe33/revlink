package main

import "time"

func interactiveCommand(args []string) bool {
	return len(args) < 2 || args[1] == "menu" || args[1] == "preview"
}

// Spread renewals across eight seconds, before the bridge's own idle deadline.
// The deadline is removed when a connection is handed off to relay.
func spareLife(mode string, seq uint64) time.Duration {
	if mode != "reality" {
		return idleLifetime
	}
	return idleLifetime - time.Duration((seq*7)%16)*500*time.Millisecond
}
