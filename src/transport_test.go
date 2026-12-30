package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestLinks(t *testing.T) {
	for _, direct := range []bool{false, true} {
		for _, mode := range append(append([]string{}, modes...), "bound", "ssh32", "ssh22") {
			t.Run(fmt.Sprintf("direct=%v/%s", direct, mode), func(t *testing.T) {
				if mode == "icmp" {
					if err := icmpLoopbackReady(); err != nil {
						t.Skipf("raw ICMP loopback unavailable: %v", err)
					}
				}
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				dir := t.TempDir() + "/keys"
				if e := initKeys([]string{"--dir", dir, "--sni", "test.example.org"}); e != nil {
					t.Fatal(e)
				}
				var calls atomic.Int32
				var ports []string
				for i := 0; i < 2; i++ {
					l, e := net.Listen("tcp4", "127.0.0.1:0")
					if e != nil {
						t.Fatal(e)
					}
					defer l.Close()
					ports = append(ports, strconv.Itoa(l.Addr().(*net.TCPAddr).Port))
					go func() {
						for {
							c, e := l.Accept()
							if e != nil {
								return
							}
							calls.Add(1)
							go func() { defer c.Close(); io.Copy(c, c) }()
						}
					}()
				}
				base, e := freshBase()
				if e != nil {
					t.Fatal(e)
				}
				addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(base+1))
				sm, cm := mode, mode
				sa := []string{"--dir", dir, "--ports", strings.Join(ports, ","), "--link", addr, "--transport", sm}
				ca := []string{"--dir", dir, "--ports", strings.Join(ports, ","), "--connect", addr, "--transport", cm}
				if mode == "reality" {
					sa = append(sa, "--reality-sni", "test.example.org")
					ca = append(ca, "--sni", "test.example.org")
				}
				server, client := portal, bridge
				if direct {
					server, client = serveDirect, dialDirect
					ca = append(ca, "--bind", "127.0.0.2")
				} else {
					sa = append(sa, "--bind", "127.0.0.2")
				}
				sock := fmt.Sprintf("test-%d.sock", time.Now().UnixNano())
				defer os.Remove(sock)
				if direct {
					ca = append(ca, "--control", sock)
				} else {
					sa = append(sa, "--control", sock)
				}
				errs := make(chan error, 16)
				go func() { errs <- server(ctx, sa) }()
				time.Sleep(100 * time.Millisecond)
				go func() { errs <- client(ctx, ca) }()
				// Local control socket is published after all TCP listeners are bound.
				deadline := time.Now().Add(5 * time.Second)
				for {
					if _, err := os.Stat(sock); err == nil {
						break
					}
					select {
					case e := <-errs:
						t.Fatalf("service startup: %v", e)
					default:
					}
					if time.Now().After(deadline) {
						t.Fatal("listener startup timeout")
					}
					time.Sleep(10 * time.Millisecond)
				}
				time.Sleep(450 * time.Millisecond)
				if direct {
					path := directPath{mode, addr, "", dir}
					if mode == "reality" {
						path.name = "test.example.org"
					}
					pp, _ := parsePorts(strings.Join(ports, ","))
					blocked := 1
					result, err := path.check(ctx, append(pp, blocked))
					if err != nil || len(result) != 3 || result[0] != "OK" || result[1] != "OK" || result[2] != "target unavailable or not allowed" {
						t.Fatalf("port check %v %v", result, err)
					}
					t.Log("direct access", result)
				}
				var wg sync.WaitGroup
				for i := 0; i < 8; i++ {
					wg.Add(1)
					go func() {
						defer wg.Done()
						c, e := net.DialTimeout("tcp4", "127.0.0.2:"+ports[i%2], time.Second)
						if e != nil {
							errs <- e
							return
						}
						defer c.Close()
						c.SetDeadline(time.Now().Add(6 * time.Second))
						b := bytes.Repeat([]byte{byte(i + 1)}, 262144)
						if _, e = c.Write(b); e != nil {
							errs <- e
							return
						}
						c.(*net.TCPConn).CloseWrite()
						got, e := io.ReadAll(c)
						if e != nil || !bytes.Equal(b, got) {
							errs <- fmt.Errorf("read %d: %v", len(got), e)
						}
					}()
				}
				wg.Wait()
				select {
				case e := <-errs:
					t.Fatalf("link error: %v", e)
				default:
				}
				if mode == "tcp" {
					if e := benchMax(ctx, []string{"--socket", sock, "--streams", "4", "--duration", "1s"}); e != nil {
						t.Error(e)
					}
				} else {
					c, e := net.DialTimeout("unix", sock, time.Second)
					if e != nil {
						t.Fatal(e)
					}
					c.SetDeadline(time.Now().Add(6 * time.Second))
					fmt.Fprintf(c, "GET /bench HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n")
					r, e := http.ReadResponse(bufio.NewReader(c), nil)
					if e != nil {
						c.Close()
						t.Fatal(e)
					}
					actual := r.Header.Get("X-RevLink-Transport")
					want := mode
					if actual != want {
						t.Errorf("mode %s want %s", actual, want)
					}
					if _, e = io.CopyN(io.Discard, r.Body, 131072); e != nil {
						t.Error(e)
					}
					c.Close()
				}
				want := int32(8)
				if direct {
					want += 2
				} // Two configured ports are also checked once each.
				if calls.Load() != want {
					t.Errorf("customer backend calls %d, want %d", calls.Load(), want)
				}
				for len(errs) > 0 {
					t.Errorf("unexpected result: %v", <-errs)
				}
			})
		}
	}
}

func TestLimits(t *testing.T) {
	for _, v := range []string{"0", "1:0", "0:6009", "65536", "80,80"} {
		if _, e := parseMappings(v); e == nil {
			t.Errorf("invalid port accepted: %s", v)
		}
	}
	if _, e := hopAddr("127.0.0.1:65534", 2); e == nil {
		t.Error("invalid hop range")
	}
	if validMode("bad") {
		t.Error("invalid mode")
	}
	if _, e := decodePair("RV3.invalid"); e == nil {
		t.Error("bad code")
	}
}
