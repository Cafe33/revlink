package main

import (
	"errors"
	"net"
	"testing"
	"time"
)

func TestCapacity521(t *testing.T) {
	r, e := parallelCapacity(sample{}, 71, func() (net.Conn, error) {
		a, b := net.Pipe()
		a.SetDeadline(time.Now().Add(8 * time.Second))
		go func() { defer b.Close(); serveSample(b, "tcp") }()
		return a, nil
	})
	if e != nil || r.Down <= 0 || r.Up <= 0 || r.parallel.loaded < 0 {
		t.Fatal(r, e)
	}
	if r.Down*r.parallel.down.Seconds() > 1074 || r.Up*r.parallel.up.Seconds() > 1074 {
		t.Fatal("byte ceiling")
	}
	if _, e = parallelCapacity(sample{}, 71, func() (net.Conn, error) { return nil, errors.New("fail") }); e == nil {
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
