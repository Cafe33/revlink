package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestCDNControlFallbackNoDirect(t *testing.T) {
	p := pair{IP: "192.0.2.1", CDNPair: true, Split: true, Iran: "192.0.2.2", IranCF: "example.com", Until: time.Now().Add(time.Minute).Unix()}
	var calls []int
	e := p.beginCDNCapable(func(ctx context.Context, q pair) error {
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("missing timeout")
		}
		calls = append(calls, q.cdnControl.Port)
		if q.cdnControl.Port == 2096 {
			return nil
		}
		return context.DeadlineExceeded
	})
	if e != nil || p.cdnControl.Port != 2096 || p.back || p.viaCF || !reflect.DeepEqual(calls, []int{0, 0, 2096}) {
		t.Fatal(e, calls, p.cdnControl)
	}
	if !p.reserved(2096) || !p.validControlEndpoint(p.cdnControl) || p.validControlEndpoint(controlEndpoint{"other.example", 2096}) || p.validControlEndpoint(controlEndpoint{"example.com", 22}) {
		t.Fatal("unauthorized endpoint")
	}
	key := make([]byte, 32)
	token := base64.RawURLEncoding.EncodeToString(key)
	if controlRouteID(token) == sharedID(key) || !validRouteSelector(controlRouteID(token)) {
		t.Fatal("selector not separated")
	}
}
func TestCDNControlWireWithoutDirectConnection(t *testing.T) {
	root := t.TempDir()
	keys := filepath.Join(root, "keys")
	if e := initKeys([]string{"--dir", keys}); e != nil {
		t.Fatal(e)
	}
	base, e := freshBase()
	if e != nil {
		t.Fatal(e)
	}
	p := pair{IP: "127.0.0.1", Iran: "127.0.0.2", Split: true, CDNPair: true, IranCF: "example.com", Pin: readText(filepath.Join(keys, "pin.txt")), Token: readText(filepath.Join(keys, "token")), Base: base, Until: time.Now().Add(time.Minute).Unix()}
	ep := controlEndpoint{"example.com", 2096}
	id := controlRouteID(p.Token)
	route := registration{ep.Host, "cf-ws", id}
	mux := &sharedMux{routes: map[registration]*edgeHub{}}
	// TLS-terminating loopback CDN, same path selector and WebSocket implementation.
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Del("X-Revlink-Route") // intermediary strips custom header
		mux.ServeHTTP(w, r)
	}))
	defer srv.Close()
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	dial := func(ctx context.Context, v controlEndpoint) (net.Conn, error) {
		if v != ep {
			return nil, errors.New("not selected")
		}
		d := websocket.Dialer{
			TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: ep.Host, MinVersion: tls.VersionTLS12},
			NetDialContext: func(cx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(cx, "tcp", srv.Listener.Addr().String())
			},
		}
		ws, res, e := d.DialContext(ctx, "wss://example.com:2096/link?rvroute="+id, http.Header{"X-Revlink-Route": []string{id}})
		if e != nil {
			if res != nil {
				res.Body.Close()
			}
			return nil, e
		}
		return newCDNCallback(wrapWS(ws), ep), nil
	}
	join := controlJoin(func(ctx context.Context, port int, host, mode, selector string) (context.Context, func(), error) {
		if registrationKey := (registration{host, mode, selector}); registrationKey != route || port != ep.Port {
			return nil, nil, errors.New("wrong registration")
		}
		h := newHub(host)
		h.control.Close()
		h.mode = mode
		q := newQueue()
		h.data = q
		mux.Lock()
		mux.routes[route] = h
		mux.Unlock()
		cleanup := func() { mux.Lock(); delete(mux.routes, route); mux.Unlock(); q.Close() }
		return context.WithValue(ctx, sharedKey{}, q), cleanup, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	agentCtx := context.WithValue(ctx, controlDialKey{}, dial)
	agentCtx = context.WithValue(agentCtx, bindKey{}, "127.0.0.1")
	done := make(chan error, 1)
	go func() { done <- servePair(agentCtx, p, root, "127.0.0.1") }()
	// No direct RPC or native callback is used. Only the temporary WSS registration
	// on Iran and the outbound WSS connection from the foreign agent.
	p.cdnControl = ep
	clientCtx := context.WithValue(ctx, controlJoinKey{}, join)
	if e := p.callCtx(clientCtx, selection{Mode: "pause"}); e != nil {
		t.Fatal("first real CDN RPC", e)
	}
	if e := p.callCtx(clientCtx, selection{Mode: "pause"}); e != nil {
		t.Fatal("second CDN RPC", e)
	}
	// A correct opaque route ID and valid TLS alone must not authorize commands.
	c, e := p.receiveCDNCtx(clientCtx, ep)
	if e != nil {
		t.Fatal(e)
	}
	c.SetDeadline(time.Now().Add(2 * time.Second))
	if e = json.NewEncoder(c).Encode(request{Key: strings.Repeat("x", 43), Select: selection{Mode: "pause"}}); e != nil {
		t.Fatal(e)
	}
	var ans response
	if e = json.NewDecoder(c).Decode(&ans); e == nil {
		t.Fatal("wrong key accepted", ans)
	}
	c.Close()
	if e := p.callCtx(clientCtx, selection{Mode: "pause"}); e != nil {
		t.Fatal("after rejected command", e)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("agent did not stop")
	}
}

func TestCDNControlSavedRoute(t *testing.T) {
	root := t.TempDir()
	key := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	p := pair{IP: "192.0.2.1", Iran: "198.51.100.1", Base: 20000, Split: true, Compact: true, IranCF: "example.com", CDNPair: true, Token: key, Pin: strings.Repeat("a", 64), Until: time.Now().Add(time.Minute).Unix(), cdnControl: controlEndpoint{"example.com", 2096}}
	s := selection{Mode: "cf-ws", Reverse: true, Edge: 2083, Ports: []int{6001}}
	if err := p.saveRoute(root, &s); err != nil {
		t.Fatal(err)
	}
	got, err := storedRoute(root)
	if err != nil || got.cdnControl != p.cdnControl || !got.CDNPair || got.renew == "" {
		t.Fatal(err, got.cdnControl)
	}
	if !got.reserved(2096) {
		t.Fatal("control port not preserved")
	}
}
