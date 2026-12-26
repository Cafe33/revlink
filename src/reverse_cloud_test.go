package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestIranEdgePlan(t *testing.T) {
	p := pair{IP: "192.0.2.1", Iran: "198.51.100.2", Split: true, Base: 21500, Token: base64.RawURLEncoding.EncodeToString(make([]byte, 32)), Pin: strings.Repeat("a", 64), Until: time.Now().Unix() + 90}
	original := p.probes("")
	if len(original) != 30 {
		t.Fatal(original)
	}
	p.IranCF = "iran.example.org"
	q, e := decodePair(p.encode())
	if e != nil || q.IranCF != p.IranCF {
		t.Fatal(e)
	}
	for _, name := range []string{"", "outside.example.org"} {
		a := q.probes(name)
		if len(a) != 32 && name == "" || len(a) != 34 && name != "" || a[len(a)-2] != (probe{"cf-ws", true}) || a[len(a)-1] != (probe{"cf-grpc", true}) {
			t.Fatal(a)
		}
	}
	s := selection{Reverse: true, SNI: p.IranCF, Mode: "cf-ws", Edge: 8443}
	if p.checkReverseEdge(s) != nil {
		t.Fatal("valid rejected")
	}
	s.SNI = "other.example.org"
	if p.checkReverseEdge(s) == nil {
		t.Fatal("wrong host")
	}
	s.SNI = p.IranCF
	s.Mode = "cf-grpc"
	if p.checkReverseEdge(s) != nil {
		t.Fatal("gRPC probe rejected")
	}
	s.Edge = 443
	s.Ports = []int{443}
	if p.checkReverseEdge(s) == nil {
		t.Fatal("conflict")
	}
	a := sample{Mode: "cf-ws", Edge: 443}
	b := sample{Mode: "cf-grpc", Edge: 443, Reverse: true}
	if len(groupOptions([]sample{a, b})) != 2 || cloudLabel(a) == cloudLabel(b) {
		t.Fatal("direction")
	}
	p.IranCF = "http://invalid.example/"
	if _, e := decodePair(p.encode()); e == nil {
		t.Fatal("invalid code")
	}
}
func TestIranEdgeRelay(t *testing.T) {
	for _, mode := range []string{"cf-ws", "cf-grpc"} {
		t.Run(mode, func(t *testing.T) {
			ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
			defer stop()
			keys := filepath.Join(t.TempDir(), "keys")
			if e := initKeys([]string{"--dir", keys}); e != nil {
				t.Fatal(e)
			}
			pin := readText(filepath.Join(keys, "pin.txt"))
			token, _ := base64.RawURLEncoding.DecodeString(readText(filepath.Join(keys, "token")))
			n := "iran.example.org"
			port := 8443
			if mode == "cf-grpc" {
				port = 443
			}
			ln, e := net.Listen("tcp4", "127.0.0.1:0")
			if e != nil {
				t.Fatal(e)
			}
			origin, closeOrigin := serveReverseOrigin(ctx, n, port, ln)
			defer closeOrigin()
			sock := fmt.Sprintf("rcf-%d.sock", time.Now().UnixNano())
			done := make(chan error, 1)
			go func() {
				done <- portal(origin, []string{"--dir", keys, "--ports", "1", "--probe-only", "--control", sock, "--transport", mode})
			}()
			for {
				if _, err := os.Stat(sock); err == nil {
					break
				}
				select {
				case e := <-done:
					t.Fatal(e)
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				case <-time.After(10 * time.Millisecond):
				}
			}
			c, e := tls.Dial("tcp", ln.Addr().String(), &tls.Config{InsecureSkipVerify: true, ServerName: n})
			if e != nil {
				t.Fatal(e)
			}
			pool := x509.NewCertPool()
			pool.AddCert(c.ConnectionState().PeerCertificates[0])
			c.Close()
			cfg := clientTLS(pin, n)
			cfg.Config.RootCAs = pool
			peer := net.JoinHostPort(n, strconv.Itoa(port))
			dial, e := newLinkDialer(ctx, mode, peer, cfg, token)
			if e != nil {
				t.Fatal(e)
			}
			dial.edgeConnect = func(ctx context.Context, _, _ string) (net.Conn, error) {
				return cfg.NetDialer.DialContext(ctx, "tcp", ln.Addr().String())
			}
			ready := make(chan error, 1)
			ctx = context.WithValue(ctx, reverseReadyKey{}, ready)
			errc := make(chan error, 1)
			go func() {
				errc <- bridgeOnce(ctx, peer, "", map[uint16]bool{1: true}, token, dial, new(atomic.Bool), new(atomic.Int64), make(chan struct{}, 1), new(atomic.Uint64), new(atomic.Uint64), new(atomic.Uint64), time.Minute, new(atomic.Uint64))
			}()
			select {
			case e := <-ready:
				if e != nil {
					t.Fatal(e)
				}
			case e := <-errc:
				t.Fatal(e)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			r, e := socketMeasure(sock, mode, 1)
			if e != nil || r.score() <= 0 || !r.Reverse {
				select {
				case err := <-errc:
					t.Log(err)
				default:
				}
				t.Fatal(r, e)
			}
			t.Logf("local reverse %s down %.1f up %.1f", mode, r.Down, r.Up)
			stop()
			<-done
		})
	}
}
