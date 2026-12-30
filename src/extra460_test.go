package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestSplitLocal32(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	listen := func() net.Listener {
		l, e := net.Listen("tcp4", "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { l.Close() })
		return l
	}
	serve := func(l net.Listener, f func(net.Conn)) {
		go func() {
			for {
				c, e := l.Accept()
				if e != nil {
					return
				}
				go f(c)
			}
		}()
	}
	dst, u, d, entry := listen(), listen(), listen(), listen()
	h := splitHub{key: bytes.Repeat([]byte{7}, 32), waiting: make(map[[32]byte]chan net.Conn), target: dst.Addr().String()}
	serve(dst, func(c net.Conn) { defer c.Close(); io.Copy(c, c) })
	serve(u, func(c net.Conn) { h.exit(ctx, c, 0) })
	serve(d, func(c net.Conn) { h.exit(ctx, c, 1) })
	paths := []string{u.Addr().String(), d.Addr().String()}
	serve(entry, func(c net.Conn) { h.entry(ctx, c, paths) })
	var wg sync.WaitGroup
	for i := range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, e := splitDial(ctx, entry.Addr().String())
			if e != nil {
				t.Error(e)
				return
			}
			defer c.Close()
			c.SetDeadline(time.Now().Add(8 * time.Second))
			p := bytes.Repeat([]byte{byte(i)}, 65536)
			c.Write(p)
			c.(*net.TCPConn).CloseWrite()
			got, e := io.ReadAll(c)
			if e != nil || !bytes.Equal(got, p) {
				t.Errorf("stream %d got %d %v", i, len(got), e)
			}
		}()
	}
	wg.Wait()
	bad := splitHub{key: []byte("wrong")}
	check := func(client *splitHub) {
		l := listen()
		go func() {
			c, e := l.Accept()
			if e == nil {
				client.entry(ctx, c, paths)
			}
		}()
		c, e := splitDial(ctx, l.Addr().String())
		if e != nil {
			t.Fatal(e)
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(2 * time.Second))
		c.Write([]byte("x"))
		var b [1]byte
		n, e := c.Read(b[:])
		if n != 0 || e == nil {
			t.Fatal("unexpected data")
		}
		if ne, ok := e.(net.Error); ok && ne.Timeout() {
			t.Fatal("stalled")
		}
	}
	check(&bad)
	d.Close()
	check(&h)
}
func TestMultiReject(t *testing.T) {
	r := t.TempDir()
	os.WriteFile(filepath.Join(r, "routes.json"), []byte(`{"Ports":[6001],"Entries":[{"Args":["direct-client","--help"]}]}`), 0600)
	if e := multiEntry(context.Background(), []string{r, r}); e == nil || e.Error() != "invalid or duplicate port 6001" {
		t.Fatal(e)
	}
}
