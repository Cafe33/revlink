package main

import (
	"context"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

func TestSmallIdle34(t *testing.T) {
	b := idleScratch()
	defer b.put()
	b.adjust(512)
	if len(*b.p) != 1024 {
		t.Fatal("idle buffer grew")
	}
	b.adjust(1024)
	if len(*b.p) != 4096 {
		t.Fatal("buffer did not grow")
	}
}
func TestRelayExit34(t *testing.T) {
	for _, expire := range []bool{false, true} {
		a, x := net.Pipe()
		b, y := net.Pipe()
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan bool, 1)
		var rx, tx atomic.Uint64
		idle := time.Minute
		if expire {
			idle = 30 * time.Millisecond
		}
		go func() { done <- relay(ctx, a, b, idle, &rx, &tx) }()
		if !expire {
			cancel()
		}
		select {
		case got := <-done:
			if got != expire {
				t.Error("wrong timeout result")
			}
		case <-time.After(2 * time.Second):
			t.Error("relay stuck")
		}
		cancel()
		x.Close()
		y.Close()
	}
}

func TestDenseScratch34(t *testing.T) {
	before := largeInUse.Load()
	b := acquireScratch()
	b.adjust(4096)
	inFlight.Add(48)
	defer inFlight.Add(-48)
	for range 4 {
		b.adjust(len(*b.p))
	}
	if len(*b.p) != denseBytes {
		t.Errorf("dense buffer size %d", len(*b.p))
	}
	b.put()
	if largeInUse.Load() != before {
		t.Fatal("buffer accounting")
	}
}

func TestTLSRecordBudget34(t *testing.T) {
	before := largeInUse.Load()
	b := idleScratch()
	for range 8 {
		b.adjustRead(len(*b.p), true)
	}
	if len(*b.p) != recordBytes {
		t.Errorf("wrong TLS buffer %d", len(*b.p))
	}
	b.put()
	if largeInUse.Load() != before {
		t.Fatal("TLS buffer accounting")
	}
}
