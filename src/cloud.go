package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gorilla/websocket"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"sync"
	"time"
)

func cloudMode(m string) bool { return m == "cf-ws" || m == "cf-grpc" }
func (p pair) cloud() bool    { return net.ParseIP(p.IP) == nil }
func (p pair) reserved(port int) bool {
	if p.cdnControl.Port != 0 && p.cdnControl.Port == port {
		return true
	}
	if p.cloud() {
		return port == p.Base
	}
	if p.Iran != "" {
		if p.Split && p.Compact {
			return port >= p.Base && port <= p.Base+compactSpan-1
		}
		if p.Split {
			return port >= p.Base && port <= p.Base+2*stride
		}
		return port >= p.Base && port <= p.Base+11
	}
	return port >= p.Base && port <= p.Base+3
}
func protoGRPC(content string) bool {
	if content == "application/grpc+proto" || content == "application/grpc" {
		return true
	}
	t, _, err := mime.ParseMediaType(content)
	return err == nil && (t == "application/grpc" || t == "application/grpc+proto")
}

func invalidProtoResponse(h http.Header) bool {
	status := h.Get("Grpc-Status")
	return (status != "" && status != "0") || !protoGRPC(h.Get("Content-Type"))
}

func domain(s string) (string, error) {
	n, e := normalizeSNI(s)
	if e != nil || n == "" {
		return "", errors.New("enter a hostname without scheme, path or port")
	}
	return n, nil
}

// Snapshot of https://www.cloudflare.com/ips-v4 and /ips-v6.
var edgeNets = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range strings.Fields("173.245.48.0/20 103.21.244.0/22 103.22.200.0/22 103.31.4.0/22 141.101.64.0/18 108.162.192.0/18 190.93.240.0/20 188.114.96.0/20 197.234.240.0/22 198.41.128.0/17 162.158.0.0/15 104.16.0.0/13 104.24.0.0/14 172.64.0.0/13 131.0.72.0/22 2400:cb00::/32 2606:4700::/32 2803:f800::/32 2405:b500::/32 2405:8100::/32 2a06:98c0::/29 2c0f:f248::/32") {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

func edgeAddr(a string) bool {
	addr, e := netip.ParseAddrPort(a)
	if e != nil {
		return false
	}
	for _, p := range edgeNets {
		if p.Contains(addr.Addr().Unmap()) {
			return true
		}
	}
	return false
}

type cfKey struct{}
type edgeQueue struct {
	port int
	in   chan net.Conn
	done chan struct{}
	once sync.Once
}

func newQueue() *edgeQueue { return &edgeQueue{in: make(chan net.Conn), done: make(chan struct{})} }
func (q *edgeQueue) Accept() (net.Conn, error) {
	select {
	case <-q.done:
		return nil, net.ErrClosed
	case c := <-q.in:
		return c, nil
	}
}
func (q *edgeQueue) Close() error   { q.once.Do(func() { close(q.done) }); return nil }
func (q *edgeQueue) Addr() net.Addr { return &net.TCPAddr{Port: q.port} }
func (q *edgeQueue) deliver(c net.Conn) bool {
	select {
	case <-q.done:
	case q.in <- c:
		return true
	case <-time.After(2 * time.Second):
	}
	c.Close()
	return false
}

type edgeHub struct {
	name    string
	control *edgeQueue
	mu      sync.Mutex
	data    *edgeQueue
	mode    string
	slots   chan struct{}
}

func newHub(name string) *edgeHub {
	return &edgeHub{name: name, control: newQueue(), slots: make(chan struct{}, 1024)}
}
func (h *edgeHub) listen(ctx context.Context, mode string, cfg *tls.Config) net.Listener {
	h.mu.Lock()
	defer h.mu.Unlock()
	q := newQueue()
	q.port = h.control.port
	h.data = q
	h.mode = mode
	context.AfterFunc(ctx, func() { q.Close() })
	return tls.NewListener(q, cfg)
}
func (h *edgeHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host := r.Host
	if h, _, e := net.SplitHostPort(host); e == nil {
		host = h
	}
	name, err := domain(host)
	if err != nil || r.TLS == nil || !strings.EqualFold(r.TLS.ServerName, name) || !h.allowed(name) {
		http.NotFound(w, r)
		return
	}
	select {
	case h.slots <- struct{}{}:
		defer func() { <-h.slots }()
	default:
		http.Error(w, "busy", 503)
		return
	}
	path := r.URL.Path
	grpc := path == rpcPath || path == rpcPair
	control := path == rpcPair || path == "/pair"
	if !control && !grpc && path != "/link" {
		http.NotFound(w, r)
		return
	}
	q := h.control
	if !control {
		h.mu.Lock()
		q = h.data
		mode := h.mode
		h.mu.Unlock()
		if q == nil || grpc != (mode == "cf-grpc") {
			http.NotFound(w, r)
			return
		}
	}
	select {
	case <-q.done:
		http.NotFound(w, r)
		return
	default:
	}
	deliver := func(c net.Conn) bool {
		if control {
			if ip, ok := r.Context().Value(edgeIPKey{}).(net.IP); ok {
				c = edgeClient{c, ip}
			} else {
				c = &namedEdge{c, name}
			}
		}
		return q.deliver(c)
	}
	if !grpc {
		u := websocket.Upgrader{WriteBufferPool: &wsPool, WriteBufferSize: 32768, HandshakeTimeout: 5 * time.Second}
		ws, e := u.Upgrade(w, r, nil)
		if e == nil {
			deliver(wrapWS(ws))
		}
		return
	}
	if r.ProtoMajor != 2 {
		w.Header().Set("X-Revlink-Error", "origin-http2-required")
		http.Error(w, "gRPC requires HTTP/2 to origin", 400)
		return
	}
	if r.Method != "POST" || !protoGRPC(r.Header.Get("Content-Type")) {
		http.Error(w, "gRPC requires a protobuf POST", 400)
		return
	}
	w.Header().Set("Content-Type", "application/grpc+proto")
	w.Header().Set("Trailer", "Grpc-Status")
	defer w.Header().Set("Grpc-Status", "0")
	w.WriteHeader(200)
	rc := http.NewResponseController(w)
	if rc.Flush() != nil {
		return
	}
	a, b := net.Pipe()
	defer b.Close()
	stop := context.AfterFunc(r.Context(), func() { b.Close() })
	defer stop()
	if !deliver(a) {
		return
	}
	go func() { webCopy(b, &rpcReader{r: r.Body}); b.Close() }()
	var source io.Reader = b
	if !control {
		queue := newEdgeBatch()
		defer queue.Close()
		go func() { queue.finish(webCopy(queue, b)) }()
		source = queue
	}
	dst := rpcWriter{w}
	buf := acquireScratch()
	defer buf.put()
	for {
		n, e := source.Read(*buf.p)
		if n > 0 {
			rc.SetWriteDeadline(time.Now().Add(20 * time.Second))
			if _, err := dst.Write((*buf.p)[:n]); err != nil || rc.Flush() != nil {
				return
			}
			rc.SetWriteDeadline(time.Time{})
			buf.adjust(n)
		}
		if e != nil {
			return
		}
	}
}

const rpcPair = "/revlink.v1.Link/Pair"

type edgeOnly struct{ net.Listener }

func (l edgeOnly) Accept() (net.Conn, error) {
	for {
		c, e := l.Listener.Accept()
		if e != nil {
			return nil, e
		}
		if edgeAddr(c.RemoteAddr().String()) {
			return c, nil
		}
		c.Close()
	}
}
func originCert(name string) (tls.Certificate, error) {
	folder := "/etc/revlink-v42/cloudflare/" + name
	c, e := tls.LoadX509KeyPair(folder+"/cert.pem", folder+"/key.pem")
	if e != nil {
		return c, e
	}
	if c.Leaf == nil || time.Now().Before(c.Leaf.NotBefore) || time.Now().After(c.Leaf.NotAfter) {
		return c, errors.New("origin certificate invalid or expired")
	}
	return c, c.Leaf.VerifyHostname(name)
}

type namedEdge struct {
	net.Conn
	name string
}

func (h *edgeHub) allowed(n string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.name == "" || h.name == n
}
func (h *edgeHub) bind(n string) { h.mu.Lock(); h.name = n; h.mu.Unlock() }
func originName(p pair, root string) (string, error) {
	if p.IP != "" {
		return domain(p.IP)
	}
	b, e := os.ReadFile(filepath.Join(root, "selected.json"))
	if os.IsNotExist(e) {
		return "", nil
	}
	if e != nil {
		return "", e
	}
	var s selection
	if e = json.Unmarshal(b, &s); e != nil {
		return "", e
	}
	return domain(s.SNI)
}
func (h *edgeHub) originTLS() *tls.Config {
	var mu sync.Mutex
	var cached *tls.Certificate
	var last string
	var until time.Time
	return &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: func(ch *tls.ClientHelloInfo) (*tls.Certificate, error) {
		n, e := domain(ch.ServerName)
		if e != nil || !h.allowed(n) {
			return nil, errors.New("invalid origin hostname")
		}
		mu.Lock()
		defer mu.Unlock()
		now := time.Now()
		if cached != nil && n == last && now.Before(until) {
			return cached, nil
		}
		dir := filepath.Join("/etc/revlink-v42/cloudflare", n)
		_, e = os.Stat(filepath.Join(dir, "cert.pem"))
		if os.IsNotExist(e) {
			_, e = os.Stat(filepath.Join(dir, "key.pem"))
		}
		var c tls.Certificate
		if os.IsNotExist(e) {
			key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
			if err != nil {
				return nil, err
			}
			leaf := &x509.Certificate{NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(1, 0, 0), DNSNames: []string{n}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
			der, err := x509.CreateCertificate(rand.Reader, leaf, leaf, &key.PublicKey, key)
			if err != nil {
				return nil, err
			}
			c = tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
			c.Leaf, e = x509.ParseCertificate(der)
		} else if e == nil {
			c, e = originCert(n)
		}
		if e != nil {
			return nil, e
		}
		cached = &c
		last = n
		until = now.Add(10 * time.Minute)
		if c.Leaf.NotAfter.Before(until) {
			until = c.Leaf.NotAfter
		}
		return cached, nil
	}}
}
func serveOrigin(ctx context.Context, p pair, root, host string) error {
	name, e := originName(p, root)
	if e != nil {
		return e
	}
	if !allowedEdge("cf-ws", strconv.Itoa(p.Base)) {
		return errors.New("unsupported HTTPS port")
	}
	ln, e := net.Listen("tcp", ":"+strconv.Itoa(p.Base))
	if e != nil {
		return e
	}
	hub := newHub(name)
	hub.control.port = p.Base
	ctx, cancel := context.WithCancel(context.WithValue(ctx, cfKey{}, hub))
	defer cancel()
	srv := &http.Server{Handler: hub, HTTP2: h2Settings(), TLSConfig: hub.originTLS(), ReadHeaderTimeout: 6 * time.Second, IdleTimeout: 90 * time.Second}
	defer srv.Close()
	errc := make(chan error, 1)
	go func() { errc <- srv.ServeTLS(edgeOnly{ln}, "", ""); cancel() }()
	e = runAgent(ctx, p, root, host)
	select {
	case err := <-errc:
		return err
	default:
		return e
	}
}
func (p pair) controlDial() (net.Conn, error) { return p.controlDialCtx(context.Background()) }
func (p pair) controlDialCtx(parent context.Context) (net.Conn, error) {
	base := clientTLS(p.Pin, "")
	if !p.cloud() {
		ctx, cancel := context.WithTimeout(parent, 6*time.Second)
		defer cancel()
		return chromeDial(ctx, base.Config, base.NetDialer, "tcp4", p.addr("control"), []string{"h2", "http/1.1"})
	}
	var failures []error
	for _, m := range []string{"cf-grpc", "cf-ws"} {
		if (m == "cf-grpc" && p.Base != 443) || !allowedEdge(m, strconv.Itoa(p.Base)) {
			continue
		}
		ctx, cancel := context.WithCancel(parent)
		d, e := newLinkDialer(ctx, m, p.addr(m), base, nil)
		if e == nil {
			d.pairing = true
			var c net.Conn
			c, e = d.DialContext(ctx, "tcp", p.addr(m))
			if e == nil {
				return &edgeControl{Conn: c, cancel: cancel}, nil
			}
		}
		cancel()
		failures = append(failures, fmt.Errorf("%s pairing: %w", m, e))
	}
	return nil, errors.Join(failures...)
}

type edgeControl struct {
	net.Conn
	cancel context.CancelFunc
}

func (c *edgeControl) Close() error { defer c.cancel(); return c.Conn.Close() }
func (d *linkDialer) outerTLS() *tls.Config {
	if cloudMode(d.mode) {
		return d.edgeTLS()
	}
	return d.tcp.Config.Clone()
}
func (d *linkDialer) webDial(ctx context.Context, n, a string) (net.Conn, error) {
	if !cloudMode(d.mode) {
		return d.tcp.NetDialer.DialContext(ctx, n, a)
	}
	if a != net.JoinHostPort(d.edgeHost, d.edgePort) {
		return nil, errors.New("invalid edge destination")
	}
	if d.edgeConnect != nil {
		return d.edgeConnect(ctx, n, a)
	}
	ips := d.pick.IPs
	if len(ips) == 0 {
		list, e := liveEdges(ctx, d.edgeHost)
		if e != nil {
			return nil, e
		}
		ips = prioritize(list, d.preferred)
	}
	c, e := d.fastTCP(ctx, ips, d.tcp.NetDialer.DialContext)
	if e == nil {
		if a, ok := ctx.Value(attemptKey{}).(*edgeAttempt); ok {
			a.record(c)
		}
	}
	return c, e
}
