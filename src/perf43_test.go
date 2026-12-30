package main

import (
	"bytes"
	"io"
	"testing"
)

func TestQuiet43(t *testing.T) {
	old := quiet460
	quiet460 = true
	defer func() { quiet460 = old }()
	for i := 0; i < 1000; i++ {
		s := acquireScratch()
		for j := 0; j < 7; j++ {
			s.adjust(120)
		}
		if len(*s.p) != 4096 {
			t.Fatal("early shrink")
		}
		s.adjust(120)
		if len(*s.p) != 1024 {
			t.Fatal("quiet")
		}
		s.adjust(1024)
		if len(*s.p) != 4096 {
			t.Fatal("growth")
		}
		s.put()
	}
}
func TestFrame43(t *testing.T) {
	for _, n := range []int{4096, 4097, 16384, 16385, 65536, 65537} {
		var b bytes.Buffer
		p := bytes.Repeat([]byte{123}, n)
		k, e := (rpcWriter{&b}).Write(p)
		if e != nil || k != n {
			t.Fatal(n, e)
		}
		out, e := io.ReadAll(&rpcReader{r: &b})
		if e != nil || !bytes.Equal(p, out) {
			t.Fatal(n, e)
		}
	}
}
