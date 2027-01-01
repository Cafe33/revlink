package main

import (
	"fmt"
	"io"
	"testing"
	"time"
)

func TestCDNSpareRenewalStagger(t *testing.T) {
	for _, mode := range []string{"cf-ws", "cf-grpc"} {
		var counts = map[time.Duration]int{}
		for i := uint64(0); i < 32; i++ {
			d := spareLife(mode, i)
			if d < 37*time.Second || d > 45*time.Second {
				t.Fatal(mode, d)
			}
			counts[d]++
		}
		if len(counts) != 16 {
			t.Fatalf("%s: %d distinct renewal slots", mode, len(counts))
		}
		for _, n := range counts {
			if n != 2 {
				t.Fatal(n)
			}
		}
	}
}
func TestCDNExpectedIdleEOF(t *testing.T) {
	for _, mode := range []string{"cf-ws", "cf-grpc"} {
		for _, e := range []error{io.EOF, io.ErrUnexpectedEOF, fmt.Errorf("wrapped: %w", io.EOF)} {
			if !expectedIdleRenew(mode, 45*time.Second, e) {
				t.Fatal(mode, e)
			}
			if expectedIdleRenew(mode, 10*time.Second, e) {
				t.Fatal("premature close misclassified", mode, e)
			}
		}
		if expectedIdleRenew(mode, 45*time.Second, fmt.Errorf("TLS auth failure")) {
			t.Fatal("unrelated error classified")
		}
	}
	if expectedIdleRenew("tcp", 45*time.Second, io.EOF) {
		t.Fatal("non-CDN behavior changed")
	}
	if !expectedIdleRenew("reality", 38*time.Second, io.EOF) {
		t.Fatal("reality behavior changed")
	}
}
