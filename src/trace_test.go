package main

import (
	"strings"
	"testing"
	"time"
)

func TestTrace(t *testing.T) {
	var s sample
	s.trace.observe(500*time.Millisecond, 25000000)
	if !strings.Contains(s.detail("First"), "short sample") {
		t.Fatal(s)
	}
	s.trace.observe(time.Second, 11437500)
	s.trace.observe(1100*time.Millisecond, 100)
	if !strings.Contains(s.detail("First"), "peak 400.0 last 183.0") {
		t.Fatal(s.detail("First"))
	}
}
func TestDefaultFull(t *testing.T) {
	p := pair{Split: true}
	for _, env := range []string{"", "full", "light", "sustain"} {
		t.Setenv("REVLINK_TEST", env)
		p.light = lightRequested()
		for _, n := range []byte{10, 20} {
			want := n
			if env == "light" {
				want = liteTick
			} else if env == "sustain" {
				want = 60
			}
			if p.ticks(n) != want {
				t.Fatal(env, p.ticks(n))
			}
		}
	}
}
