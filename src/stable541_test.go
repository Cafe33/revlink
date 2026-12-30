package main

import (
	"sync"
	"testing"
)

func TestLaneSnapshot541(t *testing.T) {
	a, b, c := new(lane), new(lane), new(lane)
	a.pending.Store(64)
	lanes := []*lane{a, b, c}
	orderLoaded(lanes, 0)
	if lanes[0] != b || lanes[1] != c || lanes[2] != a {
		t.Fatal("priority")
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 200000; i++ {
			a.pending.Store(64)
			a.pending.Store(0)
		}
	}()
	defer wg.Wait()
	for range 100000 {
		orderLoaded(lanes, 0)
		if lanes[0] == lanes[1] || lanes[0] == lanes[2] || lanes[1] == lanes[2] {
			t.Fatal("duplicate")
		}
	}
}
func TestHotBuffer541(t *testing.T) {
	old := scratchLimit.Swap(2 * mib)
	defer scratchLimit.Store(old)
	flag := constrained.Swap(false)
	defer constrained.Store(flag)
	n := inFlight.Swap(0)
	defer inFlight.Store(n)
	base := largeInUse.Load()
	s := scratch{p: borrowPayload()}
	inFlight.Store(100)
	s.adjust(16384)
	if len(*s.p) != denseBytes {
		t.Fatal("dense")
	}
	constrained.Store(true)
	s.adjust(16384)
	if len(*s.p) != recordBytes {
		t.Fatal("pressure")
	}
	s.put()
	if largeInUse.Load() != base {
		t.Fatal("leak")
	}
}
