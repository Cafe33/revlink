package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestTransientEdge(t *testing.T) {
	ips := []string{"104.16.0.1", "104.16.0.2", "104.16.0.3", "104.16.0.4"}
	for _, err := range []error{context.DeadlineExceeded, syscall.ECONNRESET, io.ErrUnexpectedEOF, errors.New("remote error: tls: internal error"), &edgeStatus{502, "gateway"}, &edgeStatus{503, "busy"}, &edgeStatus{504, "timeout"}} {
		count := 0
		a, b := net.Pipe()
		c, e := tryEdges(context.Background(), ips, 0, func(ctx context.Context, ip string) (net.Conn, error) {
			count++
			if count == 1 {
				return nil, fmt.Errorf("wrapped: %w", err)
			}
			if ip != ips[1] {
				t.Fatal(ip)
			}
			return a, nil
		})
		if e != nil || count != 2 || c != a {
			t.Fatal(count, e)
		}
		c.Close()
		b.Close()
	}
	for _, err := range []error{&edgeStatus{403, "denied"}, &edgeStatus{429, "slow"}, context.Canceled, x509.HostnameError{}, &tls.ECHRejectionError{}, errors.New("certificate pin or date invalid")} {
		count := 0
		_, e := tryEdges(context.Background(), ips, 0, func(context.Context, string) (net.Conn, error) { count++; return nil, err })
		if e == nil || count != 1 {
			t.Fatal(count)
		}
	}
	n := 0
	_, e := tryEdges(context.Background(), ips, 0, func(context.Context, string) (net.Conn, error) { n++; return nil, io.EOF })
	if n != len(ips) || e == nil {
		t.Fatal(n, e)
	}
}
func TestDeniedEdgeWire(t *testing.T) {
	for _, mode := range []string{"cf-ws", "cf-grpc"} {
		t.Run(mode, func(t *testing.T) {
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("CF-Ray", "abcd-FRA")
				w.Header().Set("Cf-Mitigated", "challenge")
				http.Error(w, "private text", 403)
			}))
			srv.EnableHTTP2 = true
			srv.StartTLS()
			defer srv.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			base := clientTLS("", "example.com")
			base.Config.RootCAs = x509.NewCertPool()
			base.Config.RootCAs.AddCert(srv.Certificate())
			d, err := newLinkDialer(ctx, mode, "example.com:443", base, nil)
			if err != nil {
				t.Fatal(err)
			}
			d.pairing = true
			d.edgeConnect = func(ctx context.Context, n, a string) (net.Conn, error) {
				return base.NetDialer.DialContext(ctx, "tcp", srv.Listener.Addr().String())
			}
			_, err = d.DialContext(ctx, "tcp", "example.com:443")
			if !deniedEdge(err) || canRetryEdge(err) || !strings.Contains(err.Error(), "abcd-FRA") || !strings.Contains(err.Error(), "challenge") || strings.Contains(err.Error(), "private text") {
				t.Fatal(err)
			}
		})
	}
}
