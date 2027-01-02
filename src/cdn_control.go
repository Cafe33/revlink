package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

// The control selector is domain-separated from every data route. It is
// routing metadata, not authentication. The normal pinned inner TLS session,
// pairing token and (for maintenance) renewal secret remain mandatory.
func controlRouteID(token string) string {
	key, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(key) != 32 {
		return ""
	}
	h := hmac.New(sha256.New, key)
	h.Write([]byte("RevLink reverse CDN control v1"))
	return fmt.Sprintf("%x", h.Sum(nil)[:16])
}

type controlEndpoint struct {
	Host string
	Port int
}

func (p pair) validControlEndpoint(v controlEndpoint) bool {
	return p.CDNPair && p.Split && p.Iran != "" && p.hasIranCDN(v.Host) && allowedEdge("cf-ws", strconv.Itoa(v.Port))
}
func (p pair) controlEndpoints() []controlEndpoint {
	if !p.CDNPair || !p.Split || p.Iran == "" {
		return nil
	}
	var out []controlEndpoint
	// Alternate configured domains at each port so an unreachable first
	// hostname never delays a healthy second hostname by a full port sweep.
	for _, port := range arvanPortOrder(edgePorts) {
		for _, host := range []string{p.IranCF, p.IranCDN2} {
			if host != "" {
				out = append(out, controlEndpoint{host, port})
			}
		}
	}
	return out
}

type cdnCallbackConn struct {
	net.Conn
	endpoint      controlEndpoint
	done          chan struct{}
	once          sync.Once
	authenticated atomic.Bool
}

func newCDNCallback(c net.Conn, v controlEndpoint) *cdnCallbackConn {
	return &cdnCallbackConn{Conn: c, endpoint: v, done: make(chan struct{})}
}
func (c *cdnCallbackConn) Close() error {
	e := c.Conn.Close()
	c.once.Do(func() { close(c.done) })
	return e
}

// The foreign side is the WebSocket client but the inner TLS server, just
// like the original raw-TCP callback. The CDN cannot read control requests.
func (p pair) rawControlWSS(ctx context.Context, endpoint controlEndpoint) (net.Conn, error) {
	addr := net.JoinHostPort(endpoint.Host, strconv.Itoa(endpoint.Port))
	if !p.validControlEndpoint(endpoint) {
		return nil, errors.New("invalid CDN control endpoint")
	}
	route := controlRouteID(p.Token)
	if route == "" {
		return nil, errors.New("invalid pairing key")
	}
	d, err := newLinkDialer(ctx, "cf-ws", addr, clientTLS(p.Pin, ""), nil)
	if err != nil {
		return nil, err
	}
	ips, err := d.edgeCandidates(ctx)
	if err != nil {
		return nil, err
	}
	return tryEdges(ctx, ips, 0, func(cx context.Context, ip string) (net.Conn, error) {
		q := d
		if ip != "" {
			q = &linkDialer{mode: d.mode, edgeHost: d.edgeHost, edgePort: d.edgePort, tcp: d.tcp, pick: edgeChoice{IPs: []string{ip}, ECH: d.pick.ECH}}
		}
		dial := websocket.Dialer{WriteBufferPool: &wsPool, WriteBufferSize: 32768, NetDialContext: q.webDial, HandshakeTimeout: 5 * time.Second, TLSClientConfig: q.edgeTLS()}
		hdr := http.Header{"User-Agent": []string{chromeUA}, "X-Revlink-Route": []string{route}}
		if a, ok := cx.Value(attemptKey{}).(*edgeAttempt); ok {
			child, cancel := context.WithDeadline(cx, a.end)
			defer cancel()
			cx = child
		}
		ws, r, e := dial.DialContext(cx, "wss://"+addr+"/link?rvroute="+route, hdr)
		if e != nil {
			if r != nil {
				e = edgeResponse(r, "/link", "WebSocket")
				r.Body.Close()
			}
			return nil, e
		}
		return newCDNCallback(wrapWS(ws), endpoint), nil
	})
}

// The pending agent offers to the configured host(s), at most one socket
// per endpoint. After commit only the selected control endpoint is offered.
// A failed CDN or absent Iran listener never prevents the direct listener.
func (p pair) offerCDN(ctx context.Context, endpoints []controlEndpoint, maintenance bool, handle func(net.Conn)) {
	var wg sync.WaitGroup
	var selected atomic.Pointer[controlEndpoint]
	for i, v := range endpoints {
		if !p.validControlEndpoint(v) {
			continue
		}
		wg.Add(1)
		go func(i int, v controlEndpoint) {
			defer wg.Done()
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Duration(i) * 250 * time.Millisecond):
			}
			delay := time.Second
			limit := 4 * time.Second
			if maintenance {
				limit = 8 * time.Second
			}
			for ctx.Err() == nil {
				if chosen := selected.Load(); chosen != nil && *chosen != v {
					return
				}
				child, cancel := context.WithTimeout(ctx, 12*time.Second)
				dial := p.rawControlWSS
				if f, ok := ctx.Value(controlDialKey{}).(func(context.Context, controlEndpoint) (net.Conn, error)); ok {
					dial = f
				}
				c, err := dial(child, v)
				cancel()
				if err == nil {
					// handle owns the socket after decoding and submitting the request.
					// Never cancel the established WS before the TLS RPC completes.
					stop := context.AfterFunc(ctx, func() { c.Close() })
					handle(c)
					cb := c.(*cdnCallbackConn)
					if cb.authenticated.Load() {
						selected.CompareAndSwap(nil, &v)
					}
					select {
					case <-cb.done:
					case <-ctx.Done():
						c.Close()
					}
					stop()
					delay = 250 * time.Millisecond
				} else {
					if deniedEdge(err) {
						return
					}
					delay = min(limit, delay+time.Second)
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(delay):
				}
			}
		}(i, v)
	}
	wg.Wait()
}

type controlDialKey struct{}
type controlJoinKey struct{}
type controlJoin func(context.Context, int, string, string, string) (context.Context, func(), error)

func (p pair) receiveCDNCtx(ctx context.Context, endpoint controlEndpoint) (net.Conn, error) {
	join := controlJoin(joinShared)
	if f, ok := ctx.Value(controlJoinKey{}).(controlJoin); ok {
		join = f
	}
	ttl, cancel := context.WithTimeout(ctx, 55*time.Second)
	c, err := p.receiveCDNWith(ttl, endpoint, join)
	if err != nil {
		cancel()
		return nil, err
	}
	return &edgeControl{Conn: c, cancel: cancel}, nil
}
func (p pair) receiveCDNWith(ctx context.Context, endpoint controlEndpoint, join controlJoin) (net.Conn, error) {
	if !p.validControlEndpoint(endpoint) {
		return nil, errors.New("invalid CDN control endpoint")
	}
	id := controlRouteID(p.Token)
	if id == "" {
		return nil, errors.New("invalid pairing key")
	}
	next, cleanup, err := join(ctx, endpoint.Port, endpoint.Host, "cf-ws", id)
	if err != nil {
		return nil, err
	}
	l, ok := next.Value(sharedKey{}).(net.Listener)
	if !ok {
		cleanup()
		return nil, errors.New("missing reverse CDN control listener")
	}
	cancelOnDone := context.AfterFunc(ctx, cleanup)
	// Close the registration after this RPC, including on failed handshakes.
	closeAll := sync.OnceFunc(func() { cancelOnDone(); cleanup() })
	for ctx.Err() == nil {
		raw, e := l.Accept()
		if e != nil {
			closeAll()
			return nil, e
		}
		// Ignore unauthenticated connections; a selector alone is not a credential.
		sub, stop := context.WithTimeout(ctx, 5*time.Second)
		inner := tls.Client(raw, clientTLS(p.Pin, "").Config)
		e = inner.HandshakeContext(sub)
		stop()
		if e != nil {
			raw.Close()
			continue
		}
		return &edgeControl{Conn: inner, cancel: closeAll}, nil
	}
	closeAll()
	return nil, ctx.Err()
}

// Always try normal control first (short, bounded), then the existing raw
// callback, then the configured Iran CDN. No ICMP ping is required.
func timedPairCall(call func(context.Context, pair) error, q pair, d time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	err := call(ctx, q)
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func (p *pair) beginCDNCapable(call func(context.Context, pair) error) error {
	e := timedPairCall(call, *p, 4*time.Second)
	if e == nil || !networkFailure(e) {
		return e
	}
	q := *p
	q.back = true
	e = timedPairCall(call, q, 6*time.Second)
	if e == nil {
		*p = q
		return nil
	}
	if !networkFailure(e) {
		return e
	}
	fmt.Println("  Direct control unavailable / trying Iran CDN WSS pairing")
	return p.beginCDNOnly(call)
}

// The selected CDN scope attempts only explicitly configured CDN control
// endpoints. No direct socket, callback listener or ICMP is needed.
func (p *pair) beginCDNOnly(call func(context.Context, pair) error) error {
	q := *p
	q.back = false
	q.viaCF = false
	q.cdnControl = controlEndpoint{}
	if p.cloud() {
		return timedPairCall(call, q, 18*time.Second)
	}
	var faults []error
	deniedHosts := map[string]bool{}
	for _, v := range p.controlEndpoints() {
		if deniedHosts[v.Host] {
			continue
		}
		if time.Now().Unix() >= p.Until {
			return errors.New("pairing expired")
		}
		q.cdnControl = v
		if e := timedPairCall(call, q, 14*time.Second); e == nil {
			*p = q
			fmt.Printf("  Paired via Iran CDN WSS:%d / no direct connection required\n", v.Port)
			return nil
		} else {
			faults = append(faults, fmt.Errorf("%s:%d: %w", v.Host, v.Port, e))
			if deniedEdge(e) {
				deniedHosts[v.Host] = true
			}
		}
	}
	if p.validFallback() {
		q.cdnControl = controlEndpoint{}
		q.viaCF = true
		q.domainName = q.FallbackHost
		if err := timedPairCall(call, q, 18*time.Second); err == nil {
			*p = q
			return nil
		} else {
			faults = append(faults, err)
		}
	}
	if len(faults) == 0 {
		return errors.New("CDN-only pairing needs a fresh Kharej code with CDN control support (RevLink 4.6.3 or later), or a configured Kharej CDN backup")
	}
	return fmt.Errorf("no authenticated control route: %w", errors.Join(faults...))
}

func callbackEndpoint(c net.Conn) controlEndpoint {
	if v, ok := c.(*cdnCallbackConn); ok {
		return v.endpoint
	}
	return controlEndpoint{}
}
