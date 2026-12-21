package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"testing"
	"time"
)

func TestPhotoBurst455(t *testing.T) {
	root := t.TempDir()
	k := filepath.Join(root, "keys")
	if e := initKeys([]string{"--dir", k, "--sni", "www.digikala.com"}); e != nil {
		t.Fatal(e)
	}
	block, e := freshSplit()
	if e != nil {
		t.Fatal(e)
	}
	p := pair{IP: "127.0.0.1", Base: block, Pin: readText(filepath.Join(k, "pin.txt")), Token: readText(filepath.Join(k, "token")), Until: time.Now().Unix() + 160}
	target, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer target.Close()
	const n = 16
	payload := bytes.Repeat([]byte("test-photo-data!"), 4096)
	go func() {
		for {
			c, e := target.Accept()
			if e != nil {
				return
			}
			go func() {
				defer c.Close()
				c.SetDeadline(time.Now().Add(8 * time.Second))
				var q [1]byte
				if _, e := io.ReadFull(c, q[:]); e == nil {
					c.Write(payload)
				}
			}()
		}
	}()
	dest := target.Addr().(*net.TCPAddr).Port
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	done := make(chan error, 1)
	go func() {
		done <- portal(ctx, []string{"--dir", k, "--transport", "reality", "--reality-sni", "www.digikala.com", "--link", "127.0.0.1:" + strconv.Itoa(p.port("reality", true)), "--bind", "127.0.0.2", "--ports", strconv.Itoa(dest)})
	}()
	select {
	case e := <-done:
		t.Fatal(e)
	case <-time.After(150 * time.Millisecond):
	}
	l, e := p.runReverse(ctx, selection{Mode: "reality", SNI: "www.digikala.com", Reverse: true, Pin: p.Pin, Peer: "127.0.0.1", Session: p.Token, Ports: []int{dest}}, root, "127.0.0.1")
	if e != nil {
		t.Fatal(e)
	}
	defer func() { stop(); l.close(); <-done }()
	if os.Getenv("REVLINK_TEST_RENEWAL") == "1" {
		time.Sleep(45100 * time.Millisecond)
	} else {
		time.Sleep(1300 * time.Millisecond)
	}
	for wave := 0; wave < 3; wave++ {
		var wg sync.WaitGroup
		lat := make([]time.Duration, n)
		gate := make(chan struct{})
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-gate
				start := time.Now()
				c, e := net.DialTimeout("tcp4", "127.0.0.2:"+strconv.Itoa(dest), time.Second)
				if e != nil {
					t.Error(e)
					return
				}
				defer c.Close()
				c.SetDeadline(time.Now().Add(10 * time.Second))
				if _, e = c.Write([]byte{1}); e != nil {
					t.Error(e)
					return
				}
				b := make([]byte, len(payload))
				if _, e = io.ReadFull(c, b[:1]); e != nil {
					t.Error(e)
					return
				}
				lat[i] = time.Since(start)
				if _, e = io.ReadFull(c, b[1:]); e != nil || !bytes.Equal(b, payload) {
					t.Errorf("invalid payload %v", e)
				}
			}()
		}
		close(gate)
		wg.Wait()
		sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
		t.Logf("burst=%d median=%s slowest=%s", wave, lat[7], lat[n-1])
		time.Sleep(450 * time.Millisecond)
	}
}
