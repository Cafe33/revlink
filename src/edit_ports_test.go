package main

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"
)

func TestEditPortsLive(t *testing.T) {
	root := t.TempDir()
	bind := func() (net.Listener, int) {
		l, e := net.Listen("tcp4", "0.0.0.0:0")
		if e != nil {
			t.Fatal(e)
		}
		return trackPort(l), l.Addr().(*net.TCPAddr).Port
	}
	a, x := bind()
	b, y := bind()
	c, z := bind()
	extra, n := bind()
	defer extra.Close()
	denied := false
	ps := portSet{root, context.Background(), []int{x, y, z}, map[int]net.Listener{x: a, y: b, z: c}, map[int]func(){}, func(l net.Listener, _ int) {
		go func() {
			for {
				c, e := l.Accept()
				if e != nil {
					return
				}
				go func() { defer c.Close(); io.Copy(c, c) }()
			}
		}()
	}, func(a, b []int) error {
		if denied {
			return errors.New("rejected")
		}
		return nil
	}}
	defer func() {
		for p := range ps.listeners {
			ps.drop(p)
		}
	}()
	for n, l := range ps.listeners {
		ps.start(l, n)
	}
	dial := func(n int) net.Conn {
		c, e := net.DialTimeout("tcp4", "127.0.0.1:"+strconv.Itoa(n), time.Second)
		if e != nil {
			t.Fatal(e)
		}
		return c
	}
	check := func(conn net.Conn) {
		conn.SetDeadline(time.Now().Add(time.Second))
		var data [1]byte
		conn.Write([]byte{7})
		if _, e := io.ReadFull(conn, data[:]); e != nil || data[0] != 7 {
			t.Fatal(e)
		}
	}
	keep := dial(x)
	defer keep.Close()
	check(keep)
	apply := func(want bool, next ...int) {
		if e := ps.apply(portEdit{ps.ports, next}); (e == nil) != want {
			t.Fatal(next, e)
		}
		check(keep)
	}
	removed := dial(y)
	defer removed.Close()
	check(removed)
	apply(false, x, x)
	apply(false)
	apply(false, x, n, z)
	check(removed)
	apply(true, x, z)
	removed.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := removed.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("session survived removal", err)
	}
	rebound, err := net.Listen("tcp4", ":"+strconv.Itoa(y))
	if err != nil {
		t.Fatal(err)
	}
	rebound.Close()
	if _, e := b.Accept(); !errors.Is(e, net.ErrClosed) {
		t.Fatal(e)
	}
	extra.Close()
	denied = true
	apply(false, x, n)
	denied = false
	apply(true, x, n)
	test := dial(n)
	check(test)
	test.Close()
	apply(true, x, n, z)
	got, e := currentPorts(root)
	if e != nil || !slices.Equal(got, []int{x, n, z}) {
		t.Fatal(got, e)
	}
}

func TestEditBackend(t *testing.T) {
	dir := t.TempDir()
	ctx := context.WithValue(context.Background(), livePortsKey{}, &livePorts{})
	p := pair{Split: true, Base: 30555, IP: "192.0.2.1", Iran: "198.51.100.1"}
	s := selection{Mode: "balance", Ports: []int{6001, 6002, 6003}}
	if e := p.saveRoute(dir, &s); e != nil {
		t.Fatal(e)
	}
	p.renew = s.Renew
	req := selection{Mode: "port-edit", Ports: s.Ports, Session: "6001,6003"}
	if changeBackend(ctx, p, dir, &s, req) == nil {
		t.Fatal("no credential")
	}
	req.Renew = s.Renew
	if e := changeBackend(ctx, p, dir, &s, req); e != nil {
		t.Fatal(e)
	}
	if portAllowed(ctx, map[uint16]bool{6002: true}, 6002) || !portAllowed(ctx, nil, 6003) {
		t.Fatal("stale policy")
	}
	req.Ports = s.Ports
	req.Session = "6001,6004"
	if changeBackend(ctx, p, dir, &s, req) == nil {
		t.Fatal("unapproved")
	}
	if e := persist(filepath.Join(dir, "approved-ports.json"), []int{6004}); e != nil {
		t.Fatal(e)
	}
	if e := changeBackend(ctx, p, dir, &s, req); e != nil {
		t.Fatal(e)
	}
	if !portAllowed(ctx, nil, 6004) || portAllowed(ctx, nil, 6003) {
		t.Fatal("new policy")
	}
}
