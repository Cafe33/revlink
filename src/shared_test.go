package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

func TestSixReverse(t *testing.T) {
	for _, mode := range []string{"cf-ws", "cf-grpc"} {
		var got []int
		best, e := scanCloud(mode, nil, true, func(port int) (sample, error) {
			got = append(got, port)
			if port == 443 {
				return sample{}, &edgeStatus{code: 403}
			}
			return sample{Down: float64(port), Up: float64(port), RTT: 50}, nil
		})
		if e != nil || best.Edge != 8443 || !slices.Equal(got, edgePorts) {
			t.Fatal(mode, e, got, best)
		}
	}
}
func TestSharedThree(t *testing.T) {
	for idx, port := range append(slices.Clone(edgePorts), 2087, 2087) {
		t.Run(strconv.Itoa(port), func(t *testing.T) {
			dir, e := os.MkdirTemp(".", "hub")
			if e != nil {
				t.Fatal(e)
			}
			defer os.RemoveAll(dir)
			m := &sharedMux{routes: map[registration]*edgeHub{}}
			srv := &http.Server{Handler: m, TLSConfig: m.config(), HTTP2: h2Settings()}
			ln, e := net.Listen("tcp4", "127.0.0.1:0")
			if e != nil {
				t.Fatal(e)
			}
			go srv.ServeTLS(ln, "", "")
			defer srv.Close()
			host := "iran.example.org"
			var stops []context.CancelFunc
			for i, p := range []int{6001, 5050, 6036} {
				mode := "cf-ws"
				if idx == 7 || (idx != 6 && i == 1) {
					mode = "cf-grpc"
				}
				ctx, stop := context.WithTimeout(context.Background(), 15*time.Second)
				defer stop()
				stops = append(stops, stop)
				keys := filepath.Join(t.TempDir(), "keys")
				if e = initKeys([]string{"--dir", keys}); e != nil {
					t.Fatal(e)
				}
				token, e := loadToken(filepath.Join(keys, "token"))
				if e != nil {
					t.Fatal(e)
				}
				k := registration{host, mode, sharedID(token)}
				l, e := net.Listen("unix", k.path(dir))
				if e != nil {
					t.Fatal(e)
				}
				defer l.Close()
				a, b := net.Pipe()
				defer b.Close()
				go m.register(ctx, a, dir)
				json.NewEncoder(b).Encode(k)
				var ack [1]byte
				if _, e = io.ReadFull(b, ack[:]); e != nil {
					t.Fatal(e)
				}
				target, e := net.Listen("tcp4", "127.0.0.1:0")
				if e != nil {
					t.Fatal(e)
				}
				defer target.Close()
				go func() {
					c, e := target.Accept()
					if e == nil {
						defer c.Close()
						fmt.Fprint(c, p)
					}
				}()
				dest := target.Addr().(*net.TCPAddr).Port
				done := make(chan error, 2)
				go func() {
					done <- portal(context.WithValue(ctx, sharedKey{}, l), []string{"--dir", keys, "--ports", fmt.Sprintf("%d:%d", p, dest), "--bind", "127.0.0.1", "--transport", mode})
				}()
				c, e := tls.Dial("tcp", ln.Addr().String(), &tls.Config{ServerName: host, InsecureSkipVerify: true})
				if e != nil {
					t.Fatal(e)
				}
				pool := x509.NewCertPool()
				pool.AddCert(c.ConnectionState().PeerCertificates[0])
				c.Close()
				cfg := clientTLS(readText(filepath.Join(keys, "pin.txt")), host)
				cfg.Config.RootCAs = pool
				peer := net.JoinHostPort(host, strconv.Itoa(port))
				ctxB := context.WithValue(ctx, bridgeContextKey{}, bridgeConfig{Local: "127.0.0.1"})
				dial, e := newLinkDialer(ctxB, mode, peer, cfg, token)
				if e != nil {
					t.Fatal(e)
				}
				dial.edgeConnect = func(ctx context.Context, _, _ string) (net.Conn, error) {
					return cfg.NetDialer.DialContext(ctx, "tcp", ln.Addr().String())
				}
				ready := make(chan error, 1)
				go func() {
					done <- bridgeOnce(context.WithValue(ctxB, reverseReadyKey{}, ready), peer, "", map[uint16]bool{uint16(dest): true}, token, dial, new(atomic.Bool), new(atomic.Int64), make(chan struct{}, 1), new(atomic.Uint64), new(atomic.Uint64), new(atomic.Uint64), time.Minute, new(atomic.Uint64))
				}()
				select {
				case e := <-ready:
					if e != nil {
						t.Fatal(e)
					}
				case e := <-done:
					t.Fatal(e)
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
			}
			for i, p := range []int{6001, 5050, 6036} {
				c, e := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", p), time.Second)
				if e != nil {
					t.Fatal(e)
				}
				c.SetDeadline(time.Now().Add(3 * time.Second))
				var buf [4]byte
				_, e = io.ReadFull(c, buf[:])
				c.Close()
				if e != nil || string(buf[:]) != strconv.Itoa(p) {
					t.Fatal(p, e, string(buf[:]))
				}
				stops[i]()
			}
		})
	}
}
