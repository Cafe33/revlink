package main

import (
	"encoding/base64"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestDualCDN(t *testing.T) {
	p := pair{IP: "192.0.2.1", Iran: "198.51.100.2", Split: true, Base: 21500, Token: base64.RawURLEncoding.EncodeToString(make([]byte, 32)), Pin: strings.Repeat("a", 64), Until: time.Now().Unix() + 90}

	var err error
	p.IranCF, p.IranCDN2, err = parseIranCDNs("te.tnimnet.ir, ssss.tnimnet.ir")
	if err != nil || p.IranCDN2 != "ssss.tnimnet.ir" || p.IranCF != "te.tnimnet.ir" {
		t.Fatal(err)
	}
	q, e := decodePair(p.encode())
	if e != nil || q.IranCF != p.IranCF || q.IranCDN2 != p.IranCDN2 {
		t.Fatal(e)
	}
	for _, bad := range []string{"a.org,", "a.org,A.org", ",a.org", "a.org,b.org,c.org", "a.org,http://b.org"} {
		if _, _, e := parseIranCDNs(bad); e == nil {
			t.Fatal(bad)
		}
	}
	for _, d := range []string{"", "de.example.org"} {
		a := q.probes(d)
		var rows []sample
		for i, v := range a[len(a)-4:] {
			mode := []string{"cf-ws", "cf-grpc"}[i%2]
			name := []string{q.IranCF, q.IranCDN2}[i/2]
			if !v.rev || v.transport() != mode {
				t.Fatal(v)
			}
			c := selection{Reverse: true, Mode: mode, SNI: name, Edge: 443}
			if err := q.checkReverseEdge(c); err != nil {
				t.Fatal(err)
			}
			c.SNI = "other.example.org"
			if q.checkReverseEdge(c) == nil {
				t.Fatal("unpaired name")
			}
			x := sample{Mode: mode, Name: name, Reverse: true, Edge: 443, cdn2: i > 1}
			rows = append(rows, x)
			if x.asProbe() != v || id45(rows, x) != i+1 {
				t.Fatal(v, i)
			}
		}
	}
}
func TestCDNGRPC(t *testing.T) {
	h := make(http.Header)
	for _, ct := range []string{"application/grpc", "application/grpc+proto", "Application/GRPC; charset=utf-8"} {
		h.Set("Content-Type", ct)
		if invalidProtoResponse(h) {
			t.Fatal(ct)
		}
	}
	h.Set("Grpc-Status", "14")
	if !invalidProtoResponse(h) {
		t.Fatal("unavailable accepted")
	}
	h.Del("Grpc-Status")
	for _, ct := range []string{"application/grpc-web", "application/grpc+json", "text/html", ""} {
		h.Set("Content-Type", ct)
		if !invalidProtoResponse(h) {
			t.Fatal(ct)
		}
	}
	h.Set("X-Revlink-Error", "origin-http2-required")
	if !strings.Contains(edgeResponse(&http.Response{StatusCode: 400, Header: h}, "test", "gRPC").Error(), "without HTTP/2") {
		t.Fatal("missing reason")
	}
}
