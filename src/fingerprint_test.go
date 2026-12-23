package main

import (
	"crypto/tls"
	"net"
	"path/filepath"
	"testing"
	"time"
)

// The Chrome parrot must still allow TLS keying-material export; the bound
// transport authenticates with it.
func TestChromeKeyingMaterial(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "keys")
	if e := initKeys([]string{"--dir", dir}); e != nil {
		t.Fatal(e)
	}
	cert, e := tls.LoadX509KeyPair(filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem"))
	if e != nil {
		t.Fatal(e)
	}
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	type result struct {
		state tls.ConnectionState
		err   error
	}
	done := make(chan result, 1)
	go func() {
		raw, e := ln.Accept()
		if e != nil {
			done <- result{err: e}
			return
		}
		raw.SetDeadline(time.Now().Add(10 * time.Second))
		c := tls.Server(raw, &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}})
		if e := c.Handshake(); e != nil {
			done <- result{err: e}
			return
		}
		done <- result{state: c.ConnectionState()}
	}()
	raw, e := net.DialTimeout("tcp4", ln.Addr().String(), 5*time.Second)
	if e != nil {
		t.Fatal(e)
	}
	defer raw.Close()
	raw.SetDeadline(time.Now().Add(10 * time.Second))
	cc, e := chromeUClient(raw, &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS13}, []string{"h2", "http/1.1"})
	if e != nil {
		t.Fatal(e)
	}
	if e := cc.Handshake(); e != nil {
		t.Fatal(e)
	}
	r := <-done
	if r.err != nil {
		t.Fatal(r.err)
	}
	se, e := r.state.ExportKeyingMaterial("EXPORTER-RevLink42", nil, 32)
	if e != nil {
		t.Fatal(e)
	}
	us := cc.ConnectionState()
	ce, e := us.ExportKeyingMaterial("EXPORTER-RevLink42", nil, 32)
	if e != nil {
		t.Fatal(e)
	}
	if string(se) != string(ce) {
		t.Fatal("keying material mismatch")
	}
}
