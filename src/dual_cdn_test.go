package main

import (
	"encoding/base64"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDualCDNPortRanking(t *testing.T) {
	p := pair{IranCF: "one.example.org", IranCDN2: "two.example.org"}
	for _, ticks := range []byte{cloudScoutTicks, 20} {
		want := map[string]int{"cf-ws": 2053, "cf-grpc": 443, "cdn2-ws": 2083, "cdn2-grpc": 2087}
		retests := 0
		test := distinctCDNPorts(func(v probe, prev *sample, ports []int) (sample, error) {
			second := v.m != v.transport()
			if prev != nil {
				retests++
			}
			return testCloudPortsOn(ports, v.transport(), prev, v.rev, ticks, func(port int, _ byte) (sample, error) {
				if second && (port == 2053 || port == 443) {
					t.Fatalf("CDN 2 attempted reserved TCP %d on %s", port, v.m)
				}
				if prev != nil && port != prev.Edge {
					t.Fatalf("retest moved from %d to %d", prev.Edge, port)
				}
				rate := 100.0
				if port == want[v.m] {
					rate = 800
				}
				return sample{Reverse: v.rev, cdn2: second, RTT: 80, Down: rate, Up: rate}, nil
			})
		})
		rows, notes := rankedTwice(p.appendIranCDNs(nil), test, func(int, int, string) {})
		if len(rows) != 4 || retests != 3 {
			t.Fatalf("rows=%d retests=%d notes=%v", len(rows), retests, notes)
		}
		got := map[string]sample{}
		for _, r := range rows {
			got[r.asProbe().m] = r
		}
		for mode, port := range want {
			if got[mode].Edge != port {
				t.Fatalf("%s selected %d, want %d", mode, got[mode].Edge, port)
			}
		}
		if _, err := orderedPicks([]sample{{Mode: "gre"}, got["cdn2-grpc"], got["cf-ws"]}, "1,2,3"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDualCDNPortScope(t *testing.T) {
	all := slices.Clone(edgePorts)
	if !slices.Contains(all, 2053) {
		t.Fatal("expected 2053")
	}
	var seen []int
	run := func() func(probe, *sample) (sample, error) {
		return distinctCDNPorts(func(v probe, prior *sample, ports []int) (sample, error) {
			seen = slices.Clone(ports)
			r := sample{Edge: 2053, Down: 100, Up: 100, RTT: 80}
			if v.m == "cf-grpc" {
				return r, errFinish
			}
			return r, nil
		})
	}
	test := run()
	test(probe{"cf-ws", false}, nil)
	test(probe{"cf-grpc", true}, nil)
	test(probe{"cdn2-ws", true}, nil)
	if !slices.Equal(seen, all) {
		t.Fatal("direct or failed test reserved a reverse port")
	}
	test(probe{"cf-ws", true}, nil)
	test(probe{"cdn2-grpc", true}, nil)
	if slices.Contains(seen, 2053) {
		t.Fatal("second hostname retained reserved port")
	}
	test(probe{"cf-ws", false}, nil)
	if !slices.Equal(seen, all) {
		t.Fatal("direct ports changed")
	}
	run()(probe{"cdn2-grpc", true}, nil)
	if !slices.Equal(seen, all) || !slices.Equal(edgePorts, all) {
		t.Fatal("reservation leaked across runs")
	}
}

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
