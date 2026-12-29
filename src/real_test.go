package main

import (
	"context"
	"crypto/tls"
	"testing"
)

func TestRealitySNI(t *testing.T) {
	for _, name := range []string{"", " ", "127.0.0.1", "https://bad.example", "bad..example"} {
		if _, e := makeReal(name, make([]byte, 32)); e == nil {
			t.Fatal(name)
		}
	}
	if _, e := listenTransport(context.Background(), "reality", "127.0.0.1:0", &tls.Config{}, "", make([]byte, 32), false); e == nil {
		t.Fatal("empty SNI accepted")
	}
	if _, e := newLinkDialer(context.Background(), "reality", "", clientTLS("", ""), make([]byte, 32)); e == nil {
		t.Fatal("empty client SNI accepted")
	}
}
