package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestEdgeGuard(t *testing.T) {
	if edgeAddr("127.0.0.1:443") || edgeAddr("10.0.0.1:443") || !edgeAddr("104.16.0.1:443") {
		t.Fatal("range")
	}
	if len(plan(true, "demo.example.org")) != 2 || len(plan(false, "")) != 26 || len(plan(false, "demo.example.org")) != 28 {
		t.Fatal("wrong test count")
	}
}
func TestProxiedRoutes(t *testing.T) {
	for _, mode := range []string{"cf-ws", "cf-grpc"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			keys := filepath.Join(root, "keys")
			if e := initKeys([]string{"--dir", keys}); e != nil {
				t.Fatal(e)
			}
			p := pair{"example.com", "", readText(filepath.Join(keys, "pin.txt")), readText(filepath.Join(keys, "token")), 443, time.Now().Unix() + 80, "", false, false, false, 0, "", ""}
			if _, e := decodePair(p.encode()); e != nil {
				t.Fatal(e)
			}
			origin := p
			origin.IP = ""
			if parsed, e := decodePair(origin.encode()); e != nil || parsed.IP != "" || !parsed.cloud() {
				t.Fatal("empty hostname code", e)
			}
			hub := newHub("")
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if mode == "cf-grpc" {
					// Model an intermediary that waits for the start of the first frame.
					buf := bufio.NewReader(r.Body)
					if _, err := buf.Peek(7); err != nil {
						return
					}
					r.Body = struct {
						io.Reader
						io.Closer
					}{buf, r.Body}
				}
				hub.ServeHTTP(w, r)
			}))
			srv.EnableHTTP2 = true
			srv.StartTLS()
			defer srv.Close()
			ctx, cancel := context.WithCancel(context.WithValue(context.Background(), cfKey{}, hub))
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- servePair(ctx, origin, root, "127.0.0.1") }()
			dial := func(pairing bool) net.Conn {
				base := clientTLS(p.Pin, p.IP)
				base.Config.RootCAs = x509.NewCertPool()
				base.Config.RootCAs.AddCert(srv.Certificate())
				dst := p.addr(mode)
				if mode == "cf-ws" {
					dst = net.JoinHostPort(p.IP, "8443")
				}
				d, e := newLinkDialer(ctx, mode, dst, base, nil)
				if e != nil {
					t.Fatal(e)
				}
				d.pairing = pairing
				d.edgeConnect = func(ctx context.Context, n, a string) (net.Conn, error) {
					return base.NetDialer.DialContext(ctx, "tcp", srv.Listener.Addr().String())
				}
				c, e := d.DialContext(ctx, "tcp", dst)
				if e != nil {
					t.Fatal(e)
				}
				if _, ok := c.(*tls.Conn); !ok {
					t.Fatal("missing inner TLS")
				}
				c.SetDeadline(time.Now().Add(7 * time.Second))
				return c
			}
			call := func(s selection) {
				c := dial(true)
				defer c.Close()
				if e := json.NewEncoder(c).Encode(request{p.Token, s}); e != nil {
					t.Fatal(e)
				}
				var res response
				if e := json.NewDecoder(c).Decode(&res); e != nil || res.Error != "" {
					t.Fatal(e, res.Error)
				}
			}
			call(selection{Mode: mode})
			c := dial(false)
			k, _ := base64.RawURLEncoding.DecodeString(p.Token)
			c.Write(append(k, 84))
			r, e := exchange(c, sample{Mode: mode}, 1)
			c.Close()
			if e != nil || r.score() <= 0 {
				t.Fatal(e, r)
			}
			call(selection{Mode: "pause"})
			ln, e := net.Listen("tcp4", "127.0.0.1:0")
			if e != nil {
				t.Fatal(e)
			}
			defer ln.Close()
			go func() {
				c, e := ln.Accept()
				if e == nil {
					defer c.Close()
					io.Copy(c, c)
				}
			}()
			_, port, _ := net.SplitHostPort(ln.Addr().String())
			num, _ := strconv.Atoi(port)
			session := []byte(strings.Repeat("x", 32))
			call(selection{Mode: mode, Session: base64.RawURLEncoding.EncodeToString(session), Ports: []int{num}})
			if n, e := originName(origin, root); e != nil || n != p.IP || hub.allowed("wrong.example.org") {
				t.Fatal(n, e)
			}
			c = dial(false)
			defer c.Close()
			status, e := openDirectTarget(c, num, session)
			if e != nil || status != targetOK {
				t.Fatal(e, status)
			}
			c.Write([]byte("hello"))
			buf := make([]byte, 5)
			if _, e = io.ReadFull(c, buf); e != nil || string(buf) != "hello" {
				t.Fatal(e)
			}
			c.Close()
			cancel()
			select {
			case <-done:
			case <-time.After(4 * time.Second):
				t.Fatal("shutdown")
			}
		})
	}
}

func TestAutoOrigin(t *testing.T) {
	h := newHub("")
	cfg := h.originTLS()
	get := func(n string) (*tls.Certificate, error) {
		return cfg.GetCertificate(&tls.ClientHelloInfo{ServerName: n})
	}
	c, e := get("demo.example.org")
	if e != nil || c.Leaf.VerifyHostname("demo.example.org") != nil {
		t.Fatal(e)
	}
	if _, e = get("../etc"); e == nil {
		t.Fatal("invalid host")
	}
	h.bind("demo.example.org")
	if _, e = get("wrong.example.org"); e == nil {
		t.Fatal("wrong host")
	}
	srv := httptest.NewUnstartedServer(h)
	srv.EnableHTTP2 = true
	srv.TLS = cfg
	srv.StartTLS()
	defer srv.Close()
	pool := x509.NewCertPool()
	pool.AddCert(c.Leaf)
	conn, e := tls.Dial("tcp", srv.Listener.Addr().String(), &tls.Config{ServerName: "demo.example.org", RootCAs: pool, NextProtos: []string{"h2"}})
	if e != nil {
		t.Fatal(e)
	}
	defer conn.Close()
	if conn.ConnectionState().NegotiatedProtocol != "h2" {
		t.Fatal("ALPN")
	}
}

func TestWSDiagnostic(t *testing.T) {
	r := &http.Response{StatusCode: 403, Header: http.Header{}}
	r.Header.Set("CF-Ray", "abc123-FRA")
	msg := upgradeError(r, "/link", errors.New("bad handshake")).Error()
	if !strings.Contains(msg, "403 CF-Ray=abc123-FRA") || !strings.Contains(msg, "/link") {
		t.Fatal(msg)
	}
	r.Header.Set("CF-Ray", "bad value")
	if rayID(r) != "" {
		t.Fatal("untrusted header")
	}
}
