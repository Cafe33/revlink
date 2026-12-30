package main

import "testing"

func TestBurstRecovery42(t *testing.T) {
	old := scratchLimit.Swap(8 << 20)
	defer scratchLimit.Store(old)
	s := acquireScratch()
	defer s.put()
	for range 4 {
		s.adjustRead(2400, true)
	}
	if len(*s.p) != recordBytes {
		t.Fatal("failed to grow")
	}
	for range 4 {
		s.adjustRead(1450, true)
	}
	if len(*s.p) != recordBytes {
		t.Fatal("short burst shrank buffer")
	}
	for range 12 {
		s.adjustRead(1450, true)
	}
	if len(*s.p) != 4096 {
		t.Fatal("not released")
	}
}
