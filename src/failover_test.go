package main

import (
	"context"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

// A dead primary must move behind the backup after downAfter failures and
// stay there until a probe succeeds.
func TestFailoverOrder(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var served [2]atomic.Int32
	var routes []*lane
	for i := 0; i < 2; i++ {
		q := newQueue()
		defer q.Close()
		l := &lane{queues: map[int]*edgeQueue{6001: q, 0: newQueue()}, label: "test"}
		routes = append(routes, l)
		go func(i int) {
			for {
				c, e := q.Accept()
				if e != nil {
					return
				}
				served[i].Add(1)
				claim(c)
				c.Close()
			}
		}(i)
	}
	primary := routes[0]
	for range downAfter {
		primary.bad()
	}
	if primary.state() != "down" {
		t.Fatal("primary not down:", primary.state())
	}
	for range 3 {
		a, b := net.Pipe()
		if !routeOne(ctx, a, 6001, routes) {
			t.Fatal("no route served")
		}
		a.Close()
		b.Close()
	}
	if served[0].Load() != 0 || served[1].Load() != 3 {
		t.Fatal("backup not used first:", served[0].Load(), served[1].Load())
	}
	primary.healthy()
	if primary.state() == "down" {
		t.Fatal("primary still down after recovery")
	}
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	if !routeOne(ctx, a, 6001, routes) || served[0].Load() != 1 {
		t.Fatal("recovered primary not preferred again")
	}
}

// Lanes without a probe socket keep the old short cooldown.
func TestNoProbeCooling(t *testing.T) {
	l := &lane{queues: map[int]*edgeQueue{6001: newQueue()}}
	for range 3 {
		l.bad()
	}
	if l.state() != "cooling" {
		t.Fatal(l.state())
	}
}
