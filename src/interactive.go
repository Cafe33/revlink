package main

import (
	"errors"
	"io"
	"net"
	"time"
)

func interactiveCommand(args []string) bool {
	return len(args) < 2 || args[1] == "menu" || args[1] == "preview"
}

// Spread REALITY and CDN spare renewals across eight seconds.
// The deadline is removed when a connection is handed off to relay.
func spareLife(mode string, seq uint64) time.Duration {
	if mode != "reality" && !cloudMode(mode) {
		return idleLifetime
	}
	return idleLifetime - time.Duration((seq*7)%16)*500*time.Millisecond
}

// A remote close at the scheduled idle renewal window is not a failed dial.
// This only runs before openStream; active traffic never uses this path.
func expectedIdleRenew(mode string, age time.Duration, err error) bool {
	var timeout net.Error
	if errors.As(err, &timeout) && timeout.Timeout() {
		return true
	}
	if age < 37*time.Second {
		return false
	}
	if mode == "reality" {
		return errors.Is(err, io.EOF)
	}
	return cloudMode(mode) && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF))
}
