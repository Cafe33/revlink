package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestUpgradeFallback(t *testing.T) {
	p := pair{IP: "192.0.2.1", Iran: "198.51.100.2", IranCF: "ir.example.org", FallbackHost: "de.example.org", FallbackPort: 8443, Base: 18719, Compact: true, Split: true, Until: time.Now().Unix() + 60}
	if p.port("control", false) != 18719 || p.port("tcp", false) != 18720 {
		t.Fatal("port mapping")
	}
	for _, e := range []error{syscall.ECONNRESET, io.EOF, context.DeadlineExceeded} {
		q := p
		calls := 0
		err := q.beginWith(func(v pair) error {
			calls++
			if v.viaCF {
				return nil
			}
			return e
		})
		if err != nil || calls != 3 || !q.viaCF || q.back {
			t.Fatal(err, q)
		}
		plan := q.probes(q.FallbackHost)
		if len(plan) != 4 {
			t.Fatal(plan)
		}
		for _, v := range plan {
			if !cloudMode(v.m) {
				t.Fatal(v)
			}
		}
	}
	n := 0
	p.beginWith(func(v pair) error { n++; return errors.New("Iran source does not match pairing IPv4") })
	if n != 1 {
		t.Fatal("retried rejection")
	}
}
func TestBackupWire(t *testing.T) {
	for _, mode := range []string{"cf-grpc", "cf-ws"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			keys := filepath.Join(root, "keys")
			if e := initKeys([]string{"--dir", keys}); e != nil {
				t.Fatal(e)
			}
			p := pair{IP: "127.0.0.1", Iran: "127.0.0.2", Pin: readText(filepath.Join(keys, "pin.txt")), Token: readText(filepath.Join(keys, "token")), FallbackHost: "example.com", FallbackPort: 443, Until: time.Now().Unix() + 30}
			h := newHub(p.FallbackHost)
			h.control.port = 443
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				r.RemoteAddr = "104.16.0.1:1234"
				r.Header.Set("CF-Connecting-IP", p.Iran)
				trustedOrigin(h).ServeHTTP(w, r)
			}))
			srv.EnableHTTP2 = true
			srv.StartTLS()
			defer srv.Close()
			ctx, cancel := context.WithTimeout(context.WithValue(context.WithValue(context.Background(), fallbackKey{}, h), bindKey{}, "127.0.0.1"), 10*time.Second)
			defer cancel()
			go servePair(ctx, p, root, "127.0.0.1")
			cfg := clientTLS(p.Pin, "example.com")
			cfg.Config.RootCAs = x509.NewCertPool()
			cfg.Config.RootCAs.AddCert(srv.Certificate())
			d, e := newLinkDialer(ctx, mode, "example.com:443", cfg, nil)
			if e != nil {
				t.Fatal(e)
			}
			d.pairing = true
			d.edgeConnect = func(ctx context.Context, n, a string) (net.Conn, error) {
				return cfg.NetDialer.DialContext(ctx, "tcp", srv.Listener.Addr().String())
			}
			c, e := d.DialContext(ctx, "tcp", "example.com:443")
			if e != nil {
				t.Fatal(e)
			}
			defer c.Close()
			c.SetDeadline(time.Now().Add(4 * time.Second))
			if e = json.NewEncoder(c).Encode(request{p.Token, selection{Mode: "pause"}}); e != nil {
				t.Fatal(e)
			}
			var res response
			if e = json.NewDecoder(c).Decode(&res); e != nil || res.Error != "" {
				t.Fatal(e, res.Error)
			}
		})
	}
}
