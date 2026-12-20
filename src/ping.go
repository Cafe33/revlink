package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

const pingFile = "/proc/sys/net/ipv4/icmp_echo_ignore_all"

func pingStatus(path string) string {
	switch strings.TrimSpace(readText(path)) {
	case "0":
		return "ON"
	case "1":
		return "OFF"
	}
	return "unknown"
}
func togglePing(path string) error {
	var val string
	switch pingStatus(path) {
	case "ON":
		val = "1"
	case "OFF":
		val = "0"
	default:
		return errors.New("IPv4 ping control unavailable")
	}
	f, e := os.OpenFile(path, os.O_WRONLY, 0)
	if e != nil {
		return e
	}
	_, e = f.WriteString(val + "\n")
	if err := f.Close(); e == nil {
		e = err
	}
	if e != nil {
		return e
	}
	if strings.TrimSpace(readText(path)) != val {
		return errors.New("could not confirm IPv4 ping change")
	}
	fmt.Println("  IPv4 ping replies on THIS host:", pingStatus(path), "(runtime only)")
	return nil
}
