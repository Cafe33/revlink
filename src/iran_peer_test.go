package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIranPeerPanel(t *testing.T) {
	d := t.TempDir()
	s := selection{Peer: "192.0.2.1", Mode: "cf-ws", SNI: "foreign.example.org"}
	if iranPeer(d, s) != "CF Kharej foreign.example.org" || iranPeer(d, selection{}) != "unknown" {
		t.Fatal("fallback")
	}
	os.WriteFile(filepath.Join(d, "iran-host"), []byte("iran.example.org\n"), 0600)
	os.WriteFile(filepath.Join(d, "pair.json"), []byte(`{"IP":"203.0.113.1","Iran":"192.0.2.2","Token":"PRIVATE"}`), 0600)
	s.Reverse = true
	s.SNI = "cf.example.org"
	for _, v := range []selection{s, {Mode: "balance", Group: []selection{s}}} {
		if got := iranPeer(d, v); got != "CF Iran cf.example.org | Kharej 203.0.113.1 | Iran iran.example.org | Iran 192.0.2.2" {
			t.Fatal(got)
		}
	}
}
