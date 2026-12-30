package main

import (
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

func TestCapacity521(t *testing.T) {
	var opens atomic.Int32
	r, e := parallelCapacity(sample{}, 72, func() (net.Conn, error) {
		opens.Add(1)
		a, b := net.Pipe()
		a.SetDeadline(time.Now().Add(8 * time.Second))
		go func() { defer b.Close(); serveSample(b, "tcp") }()
		return a, nil
	})
	if opens.Load() != 33 {
		t.Fatal(opens.Load(), e)
	}
	if e != nil || r.Down <= 0 || r.Up <= 0 || r.parallel.loaded < 0 {
		t.Fatal(r, e)
	}
	if r.Down*r.parallel.down.Seconds() > 8591 || r.Up*r.parallel.up.Seconds() > 8591 {
		t.Fatal("byte ceiling")
	}
	if _, e = parallelCapacity(sample{}, 72, func() (net.Conn, error) { return nil, errors.New("fail") }); e == nil {
		t.Fatal("accepted failed batch")
	}
}
func TestQueue521(t *testing.T) {
	slots := make(chan struct{}, 1)
	if !bulkTurn(slots) || bulkTurn(slots) {
		t.Fatal("bounded admission")
	}
	<-slots
	var q burstQueue
	now := time.Now()
	if !q.classify(256, now) || q.classify(65536, now) || !q.classify(1024, now) || !q.classify(8192, now.Add(time.Second)) {
		t.Fatal("burst policy")
	}
	if shareScratch(32*mib, 1024*mib, 16) != 4*mib {
		t.Fatal("budget")
	}
}
