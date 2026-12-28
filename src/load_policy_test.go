package main

import (
	"context"
	"io"
	"net"
	"testing"
	"time"
)

func TestDemand523(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var g demandGate
	g.Store(2)
	if !waitForDemand(ctx, 1, &g) {
		t.Fatal("worker missing")
	}
	done := make(chan bool, 1)
	go func() { done <- waitForDemand(ctx, 2, &g) }()
	select {
	case <-done:
		t.Fatal("idle worker ran")
	case <-time.After(15 * time.Millisecond):
	}
	g.Store(3)
	if !<-done {
		t.Fatal("wake failed")
	}
	g.Store(1)
	cancel()
	if waitForDemand(ctx, 2, &g) {
		t.Fatal("cancel")
	}
	if recoveryDelay(1) != 2*time.Second || recoveryDelay(40) != 16*time.Second {
		t.Fatal("backoff")
	}
}
func TestScratchPressure523(t *testing.T) {
	old := scratchLimit.Swap(recordBytes)
	defer scratchLimit.Store(old)
	flag := constrained.Swap(true)
	defer constrained.Store(flag)
	a, b := acquireScratch(), acquireScratch()
	defer a.put()
	defer b.put()
	a.adjust(4096)
	b.adjust(4096)
	if len(*a.p) != recordBytes || len(*b.p) != 4096 {
		t.Fatal("unexpected buffer sizes")
	}
	for range 3 {
		a.adjust(100)
	}
	for range 10 {
		b.adjust(4096)
	}
	if len(*b.p) != recordBytes || len(*a.p) != 4096 {
		t.Fatal("budget not reused")
	}
}
func TestRelayIdle523(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	a, b := net.Pipe()
	c, d := net.Pipe()
	defer b.Close()
	defer d.Close()
	finished := make(chan bool, 1)
	go func() { finished <- relay(ctx, a, c, 300*time.Millisecond, nil, nil) }()
	for range 3 {
		time.Sleep(130 * time.Millisecond)
		go b.Write([]byte{7})
		var data [1]byte
		if _, e := io.ReadFull(d, data[:]); e != nil || data[0] != 7 {
			t.Fatal("active stream interrupted", e)
		}
	}
	if !<-finished {
		t.Fatal("expected idle expiry")
	}
}
