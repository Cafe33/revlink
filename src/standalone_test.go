package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestStandaloneTLS(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	cfg := &tls.Config{ServerName: "example.com", RootCAs: pool, MinVersion: tls.VersionTLS13}
	if _, e := tlsProbe(context.Background(), srv.Listener.Addr().String(), cfg); e != nil {
		t.Fatal(e)
	}
	cfg.ServerName = "wrong.invalid"
	if _, e := tlsProbe(context.Background(), srv.Listener.Addr().String(), cfg); e == nil {
		t.Fatal("wrong hostname accepted")
	}
}
func TestStandaloneRanking(t *testing.T) {
	rows := tlsRank(context.Background(), []string{"104.16.0.1", "104.16.0.2", "127.0.0.1", "104.16.0.3"}, nil, func(_ context.Context, a string, _ *tls.Config) (float64, error) {
		switch a {
		case "104.16.0.1:443":
			return 72, nil
		case "104.16.0.2:443":
			return 45, nil
		case "104.16.0.3:443":
			return 0, errors.New("timeout")
		default:
			t.Error("unexpected target")
			return 0, nil
		}
	})
	if len(rows) != 2 || rows[0].ip != "104.16.0.2" {
		t.Fatal(rows)
	}
	for _, args := range [][]string{{"--host", "invalid/path"}, {"--host", "example.org", "--save"}, {"--host", "example.org", "--reset"}} {
		if edgePick(context.Background(), args) == nil {
			t.Fatal(args)
		}
	}
}
