package main

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSharedSelectorHeaderOrQuery(t *testing.T) {
	a, b := strings.Repeat("a", 32), strings.Repeat("b", 32)
	for _, tc := range []struct {
		query, header, want string
		ok                  bool
	}{
		{"", a, a, true}, {"?rvroute=" + a, "", a, true}, {"?rvroute=" + a, a, a, true},
		{"?rvroute=" + a, b, "", false}, {"?rvroute=" + a + "&rvroute=" + b, "", "", false},
		{"?rvroute=invalid", "", "", false}, {"", "invalid", "", false}, {"", "", "", true},
	} {
		r := httptest.NewRequest("GET", "https://iran.example.org/link"+tc.query, nil)
		if tc.header != "" {
			r.Header.Set("X-Revlink-Route", tc.header)
		}
		got, ok := sharedRouteSelector(r, "cf-ws")
		if got != tc.want || ok != tc.ok {
			t.Fatal(tc, got, ok)
		}
	}
	r := httptest.NewRequest("POST", "https://iran.example.org"+rpcPath+"?rvroute="+a, nil)
	got, ok := sharedRouteSelector(r, "cf-grpc")
	if got != "" || !ok {
		t.Fatal(got, ok)
	}
}
func TestSharedWSSHeaderDropped(t *testing.T) {
	host := "iran.example.org"
	a, b := strings.Repeat("a", 32), strings.Repeat("b", 32)
	mux := &sharedMux{routes: map[registration]*edgeHub{}}
	for _, id := range []string{a, b} {
		h := newHub(host)
		h.data = newQueue()
		h.mode = "cf-ws"
		mux.routes[registration{host, "cf-ws", id}] = h
	}
	request := func(q string, header string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "https://"+host+"/link"+q, nil)
		r.TLS = &tls.ConnectionState{ServerName: host}
		if header != "" {
			r.Header.Set("X-Revlink-Route", header)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	// Missing Upgrade headers deliberately trigger a 400 once routing succeeds.
	if w := request("?rvroute="+a, ""); w.Code != http.StatusBadRequest {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := request("", a); w.Code != http.StatusBadRequest {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := request("", ""); w.Code != http.StatusNotFound || w.Header().Get("X-Revlink-Error") != "route-not-registered" {
		t.Fatal(w.Code, w.Header())
	}
	if w := request("?rvroute="+a, b); w.Code != http.StatusNotFound || w.Header().Get("X-Revlink-Error") != "invalid-route-selector" {
		t.Fatal(w.Code, w.Header())
	}
}
func TestSharedRegistrationRetriesOldRouteCleanup(t *testing.T) {
	k := registration{"iran.example.org", "cf-ws", strings.Repeat("a", 32)}
	pipe := func(accept bool) net.Conn {
		c, s := net.Pipe()
		go func() {
			defer s.Close()
			var got registration
			if json.NewDecoder(s).Decode(&got) != nil || got != k {
				return
			}
			if accept {
				s.Write([]byte{1})
			} else {
				s.Write([]byte{0})
			}
		}()
		return c
	}
	n := 0
	c, e := registerSharedRoute(context.Background(), pipe(false), k, func(ctx context.Context) (net.Conn, error) {
		n++
		if n == 1 {
			return nil, errors.New("old control socket closed")
		}
		return pipe(true), nil
	})
	if e != nil || n != 2 {
		t.Fatal(n, e)
	}
	c.Close()
	ctx, stop := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer stop()
	_, e = registerSharedRoute(ctx, nil, k, func(context.Context) (net.Conn, error) { return nil, errors.New("offline") })
	if !errors.Is(e, context.DeadlineExceeded) {
		t.Fatal(e)
	}
}

// Exercise real WSS, outer TLS, inner pinned TLS and the existing authentication
// proof for two routes even when the intermediary removes the custom header.
// The only omitted production component is the Unix-socket relay.
func TestSharedWSS2096AuthenticatedWithoutHeader(t *testing.T) {
	host := "iran.example.org"
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	mux := &sharedMux{routes: map[registration]*edgeHub{}}
	type local struct {
		keys  string
		token []byte
		hub   *edgeHub
	}
	var routes []local
	for i := 0; i < 2; i++ {
		keys := filepath.Join(t.TempDir(), "keys")
		if err := initKeys([]string{"--dir", keys}); err != nil {
			t.Fatal(err)
		}
		token, err := loadToken(filepath.Join(keys, "token"))
		if err != nil {
			t.Fatal(err)
		}
		cert, err := tls.LoadX509KeyPair(filepath.Join(keys, "cert.pem"), filepath.Join(keys, "key.pem"))
		if err != nil {
			t.Fatal(err)
		}
		h := newHub(host)
		h.mode = "cf-ws"
		h.data = newQueue()
		defer h.data.Close()
		mux.routes[registration{host, "cf-ws", sharedID(token)}] = h
		routes = append(routes, local{keys, token, h})
		listener := tls.NewListener(h.data, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13})
		defer listener.Close()
		go func(marker byte, token []byte, l net.Listener) {
			c, err := l.Accept()
			if err != nil {
				return
			}
			defer c.Close()
			c.SetDeadline(time.Now().Add(4 * time.Second))
			proof := make([]byte, tokenLength)
			if _, err = io.ReadFull(c, proof); err != nil || subtle.ConstantTimeCompare(proof, linkProof(c, "cf-ws", token)) != 1 {
				return
			}
			c.Write([]byte{authOK, marker})
		}(byte(i+1), token, listener)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Del("X-Revlink-Route") // simulate intermediary removing it
		mux.ServeHTTP(w, r)
	}), TLSConfig: mux.config(), HTTP2: h2Settings()}
	go server.ServeTLS(ln, "", "")
	defer server.Close()
	outer, err := tls.Dial("tcp", ln.Addr().String(), &tls.Config{ServerName: host, InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	ca := x509.NewCertPool()
	ca.AddCert(outer.ConnectionState().PeerCertificates[0])
	outer.Close()
	for i, r := range routes {
		pin := readText(filepath.Join(r.keys, "pin.txt"))
		cfg := clientTLS(pin, host)
		cfg.Config.RootCAs = ca
		cx := context.WithValue(ctx, bridgeContextKey{}, bridgeConfig{Local: "127.0.0.1"})
		d, err := newLinkDialer(cx, "cf-ws", host+":2096", cfg, r.token)
		if err != nil {
			t.Fatal(err)
		}
		d.edgeConnect = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return cfg.NetDialer.DialContext(ctx, "tcp", ln.Addr().String())
		}
		c, err := d.DialContext(cx, "tcp", host+":2096")
		if err != nil {
			t.Fatal(err)
		}
		c.SetDeadline(time.Now().Add(4 * time.Second))
		if _, err = c.Write(linkProof(c, "cf-ws", r.token)); err != nil {
			t.Fatal(err)
		}
		var reply [2]byte
		_, err = io.ReadFull(c, reply[:])
		c.Close()
		if err != nil || reply[0] != authOK || reply[1] != byte(i+1) {
			t.Fatal(i, reply, err)
		}
	}
}
