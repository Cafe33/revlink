package main

import "testing"

func TestArvan(t *testing.T) {
	a := "185.143.233.235:443"
	if !cdnAddr(a) || edgeAddr(a) || cdnAddr("127.0.0.1:443") || !cdnAddr("104.16.0.1:443") || !cdnAddr("185.143.234.235:8443") {
		t.Fatal("edge isolation")
	}
}
