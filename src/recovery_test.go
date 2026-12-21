package main

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestProbe453(t *testing.T) {
	q := newQueue()
	defer q.Close()
	l := lane{queues: map[int]*edgeQueue{0: q}}
	go func() {
		c, e := q.Accept()
		if e != nil {
			return
		}
		defer c.Close()
		if claim(c) {
			if b, _ := readByte(c); b == 33 {
				serveSampleBody(c, "tcp")
			}
		}
	}()
	if !l.probe(context.Background()) || l.rtt.Load() == 0 {
		t.Fatal("probe failed")
	}
}
func TestAllRoutesCooling(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var routes []*lane
	for i := 0; i < 3; i++ {
		q := newQueue()
		defer q.Close()
		l := &lane{queues: map[int]*edgeQueue{6001: q}}
		l.retry.Store(time.Now().Add(5 * time.Second).UnixNano())
		routes = append(routes, l)
		go func(ok bool) {
			c, e := q.Accept()
			if e != nil {
				return
			}
			defer c.Close()
			if ok {
				claim(c)
			}
		}(i == 2)
	}
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	if !routeOne(ctx, a, 6001, routes) {
		t.Fatal("healthy third route skipped when all three in cooldown")
	}
}
