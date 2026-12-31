package main

import "testing"

func TestLowRAMRecordReturn(t *testing.T) {
	old := smallVM
	defer func() { smallVM = old }()
	smallVM = true
	before := largeInUse.Load()
	s := idleScratch()
	s.adjustRead(1024, true)
	if len(*s.p) != recordBytes {
		s.put()
		t.Fatal("expected a single record")
	}
	s.put()
	if largeInUse.Load() != before {
		t.Fatal("scratch budget leak")
	}
}

func TestLowRAMBudgetExhausted(t *testing.T) {
	old := smallVM
	limit := scratchLimit.Swap(0)
	defer func() { smallVM = old; scratchLimit.Store(limit) }()
	smallVM = true
	before := largeInUse.Load()
	s := idleScratch()
	s.adjustRead(1024, true)
	defer s.put()
	if len(*s.p) >= recordBytes || largeInUse.Load() != before {
		t.Fatal("allocation exceeded scratch budget")
	}
}
