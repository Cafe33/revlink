package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"github.com/gorilla/websocket"
	kcp "github.com/xtaci/kcp-go/v5"

	"io"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"
)

var modes = []string{"tcp", "game", "ws", "wss", "http", "https", "h2c", "grpc", "reality", "udp", "udp-hop", "icmp"}

func validMode(m string) bool {
	if m == "ssh32" || m == "ssh22" || cloudMode(m) || m == "bound" || nativeLink(m) {
		return true
	}
	for _, v := range modes {
		if m == v {
			return true
		}
	}
	return false
}
func isKCP(m string) bool  { return m == "game" || m == "udp" || m == "udp-hop" }
func isICMP(m string) bool { return m == "icmp" }
func isWeb(m string) bool {
	return cloudMode(m) || m == "ws" || m == "wss" || m == "http" || m == "h2c" || m == "https" || m == "grpc"
}
func hopAddr(a string, i int) (string, error) {
	h, p, e := net.SplitHostPort(a)
	if e != nil {
		return "", e
	}
	n, e := strconv.Atoi(p)
	if e != nil || n < 1 || n+i > 65535 {
		return "", errors.New("invalid UDP port range")
	}
	return net.JoinHostPort(h, strconv.Itoa(n+i)), nil
}

// Only configure the owning socket, never each accepted session on a shared listener.
func udpBuffers(u interface {
	SetReadBuffer(int) error
	SetWriteBuffer(int) error
}) {
	_ = u.SetReadBuffer(4 << 20)
	_ = u.SetWriteBuffer(4 << 20)
}
func tune(c *kcp.UDPSession) {
	c.SetStreamMode(true)
	c.SetWindowSize(udpStart, udpMax)
	c.SetNoDelay(1, 10, 2, 1)
	c.SetACKNoDelay(true)
	c.SetWriteDelay(false)
	c.SetMtu(1350)
}

type delayed struct {
	net.Conn
	once sync.Once
}

func (c *delayed) Close() error {
	c.once.Do(func() { c.SetDeadline(time.Now()); time.AfterFunc(2*time.Second, func() { c.Conn.Close() }) })
	return nil
}
func (l *linkListener) startUDP(mode, addr string, cfg *tls.Config) error {
	count := 1
	if mode == "udp-hop" {
		count = 3
	}
	for i := 0; i < count; i++ {
		a, e := hopAddr(addr, i)
		if e != nil {
			return e
		}
		data, parity := fec(mode)
		u, e := kcp.ListenWithOptions(a, nil, data, parity)
		if e != nil {
			return e
		}
		udpBuffers(u)
		l.extra = append(l.extra, u)
	}
	for _, u := range l.extra {
		go func() {
			for {
				c, e := u.Accept()
				if e != nil {
					l.cancel()
					return
				}
				tuneSession(mode, c.(*kcp.UDPSession))
				l.deliver(tls.Server(&delayed{Conn: gameConn(mode, c.(*kcp.UDPSession))}, cfg))
			}
		}()
	}
	return nil
}

type wsConn struct {
	net.Conn
	w      *websocket.Conn
	reader io.Reader
}

func wrapWS(w *websocket.Conn) net.Conn {
	w.SetReadLimit(1 << 20)
	return &wsConn{Conn: w.UnderlyingConn(), w: w}
}
func (c *wsConn) Read(p []byte) (int, error) {
	for {
		if c.reader == nil {
			kind, r, e := c.w.NextReader()
			if e != nil {
				return 0, e
			}
			if kind != websocket.BinaryMessage {
				return 0, errors.New("expected binary")
			}
			c.reader = r
		}
		n, e := c.reader.Read(p)
		if e == io.EOF {
			c.reader = nil
			if n == 0 {
				continue
			}
			return n, nil
		}
		return n, e
	}
}
func (c *wsConn) Write(p []byte) (int, error) {
	if e := c.w.WriteMessage(websocket.BinaryMessage, p); e != nil {
		return 0, e
	}
	return len(p), nil
}
func (c *wsConn) SetWriteDeadline(t time.Time) error { return c.w.SetWriteDeadline(t) }
func (c *wsConn) SetDeadline(t time.Time) error {
	c.w.SetWriteDeadline(t)
	return c.Conn.SetDeadline(t)
}

// HTTPS streams already have a flow-controlled request reader. Read it
// directly instead of copying it through a second userspace pipe.
type httpsRequestConn struct {
	net.Conn
	body    io.ReadCloser
	control *http.ResponseController
}

func (c *httpsRequestConn) Read(p []byte) (int, error) { return c.body.Read(p) }
func (c *httpsRequestConn) Close() error {
	err := c.Conn.Close()
	c.body.Close()
	return err
}
func (c *httpsRequestConn) SetReadDeadline(t time.Time) error {
	return c.control.SetReadDeadline(t)
}
func (c *httpsRequestConn) SetDeadline(t time.Time) error {
	return errors.Join(c.SetReadDeadline(t), c.SetWriteDeadline(t))
}

const connectOK = "HTTP/1.1 200 Connection Established\r\n\r\n"

var connectReaders = sync.Pool{New: func() any { return bufio.NewReader(nil) }}

type bufferedConnect struct {
	net.Conn
	extra *bytes.Reader
}

func (c *bufferedConnect) Read(p []byte) (int, error) {
	if c.extra.Len() != 0 {
		return c.extra.Read(p)
	}
	return c.Conn.Read(p)
}

func readConnectResponse(raw net.Conn) (net.Conn, error) {
	r := connectReaders.Get().(*bufio.Reader)
	r.Reset(raw)
	defer func() {
		r.Reset(nil)
		connectReaders.Put(r)
	}()
	resp, err := http.ReadResponse(r, &http.Request{Method: "CONNECT"})
	if err != nil {
		return raw, err
	}
	if resp.StatusCode != 200 {
		return raw, fmt.Errorf("CONNECT status %d", resp.StatusCode)
	}
	return connectPayload(raw, r), nil
}

func connectPayload(raw net.Conn, r *bufio.Reader) net.Conn {
	if r.Buffered() == 0 {
		return raw
	}
	data, _ := r.Peek(r.Buffered())
	return &bufferedConnect{Conn: raw, extra: bytes.NewReader(bytes.Clone(data))}
}

func (l *linkListener) startWeb(mode, addr string, cfg *tls.Config, direct bool) error {
	ln, e := linkTCP(addr)
	if e != nil {
		return e
	}
	l.tcp = ln
	slots := make(chan struct{}, 2048)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			http.Error(w, "busy", 503)
			return
		}
		if mode == "ws" || mode == "wss" {
			if r.URL.Path != "/link" {
				http.NotFound(w, r)
				return
			}
			u := websocket.Upgrader{WriteBufferPool: &wsPool, WriteBufferSize: 32768, HandshakeTimeout: 5 * time.Second}
			ws, e := u.Upgrade(w, r, nil)
			if e == nil {
				l.deliver(tls.Server(wrapWS(ws), cfg))
			}
			return
		}
		if mode == "grpc" {
			if !rpcRequest(r) {
				http.Error(w, "invalid RPC", 400)
				return
			}
			w.Header().Set("Content-Type", "application/grpc+proto")
			w.Header().Set("Trailer", "Grpc-Status")
			defer w.Header().Set("Grpc-Status", "0")
		} else if r.Method != "CONNECT" || r.ContentLength > 0 {
			http.Error(w, "CONNECT required", 405)
			return
		}
		if mode == "http" {
			h, ok := w.(http.Hijacker)
			if !ok {
				return
			}
			raw, buf, e := h.Hijack()
			if e != nil {
				return
			}
			raw.SetDeadline(time.Now().Add(5 * time.Second))
			if buf.Reader.Buffered() != 0 {
				raw.Close()
				return
			}
			if _, e = io.WriteString(raw, connectOK); e != nil {
				raw.Close()
				return
			}
			l.deliver(tls.Server(raw, cfg))
			return
		}
		if r.ProtoMajor != 2 {
			http.Error(w, "HTTP/2 required", 505)
			return
		}
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		a, b := net.Pipe()
		defer b.Close()
		stop := context.AfterFunc(r.Context(), func() { b.Close() })
		defer stop()
		var src io.Reader = r.Body
		var dst io.Writer = w
		if mode == "grpc" {
			src = &rpcReader{r: r.Body}
			dst = rpcWriter{w}
		}
		rc := http.NewResponseController(w)
		var inner net.Conn = a
		// Keep the request pump for reverse HTTPS, where concurrent uploads
		// otherwise compete with short requests on the receive path.
		if mode == "https" && direct {
			c := &httpsRequestConn{Conn: a, body: r.Body, control: rc}
			defer c.Close()
			inner = c
		} else {
			go func() { webCopy(b, src); b.Close() }()
		}
		l.deliver(tls.Server(inner, cfg))
		buf := acquireScratch()
		defer buf.put()
		for {
			n, e := b.Read(*buf.p)
			if n > 0 {
				rc.SetWriteDeadline(time.Now().Add(20 * time.Second))
				if _, err := dst.Write((*buf.p)[:n]); err != nil {
					return
				}
				if rc.Flush() != nil {
					return
				}
				rc.SetWriteDeadline(time.Time{})
				buf.adjust(n)
			}
			if e != nil {
				return
			}
		}
	})
	srv := &http.Server{HTTP2: h2Settings(), Handler: handler, ReadHeaderTimeout: 6 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16384, TLSConfig: cfg.Clone()}
	if mode == "h2c" {
		srv.Protocols = new(http.Protocols)
		srv.Protocols.SetUnencryptedHTTP2(true)
	}
	context.AfterFunc(l.ctx, func() { srv.Close() })
	go func() {
		if mode == "grpc" || mode == "https" || mode == "wss" {
			if mode == "wss" {
				srv.TLSNextProto = map[string]func(*http.Server, *tls.Conn, http.Handler){}
			}
			srv.ServeTLS(ln, "", "")
		} else {
			srv.Serve(ln)
		}
		l.cancel()
	}()
	return nil
}
func (d *linkDialer) h2Conn(ctx, deadline context.Context, addr string) (net.Conn, error) {
	rd, wr := io.Pipe()
	reqCtx, cancel := context.WithCancel(ctx)
	scheme := "https"
	if d.mode == "h2c" {
		scheme = "http"
	}
	req, e := http.NewRequestWithContext(reqCtx, "CONNECT", scheme+"://"+addr, rd)
	if e != nil {
		cancel()
		rd.Close()
		wr.Close()
		return nil, e
	}
	req.Header.Set("User-Agent", chromeUA)
	req.Header.Set("Accept", "*/*")
	if d.mode == "grpc" || d.mode == "cf-grpc" {
		req.Method = "POST"
		req.URL.Path = rpcPath
		if d.routeID != "" {
			req.Header.Set("X-Revlink-Route", d.routeID)
		}
		if d.pairing {
			req.URL.Path = rpcPair
		}
		req.Header.Set("Content-Type", "application/grpc+proto")
		req.Header.Set("Te", "trailers")
		req.Header.Set("User-Agent", "grpc-go/1.64.0")
	}
	// Allow request data to flow even when an intermediary buffers response
	// headers until it sees a non-empty request body.
	a, b := net.Pipe()
	rpc := d.mode == "grpc" || d.mode == "cf-grpc"
	var batch *edgeBatch
	var dst io.Writer = wr
	if rpc {
		dst = rpcWriter{wr}
		if d.mode == "cf-grpc" && !d.pairing {
			batch = newEdgeBatch()
			req.Body = batch
			dst = rpcWriter{batch}
		}
	}
	stop := context.AfterFunc(deadline, cancel)
	cleanup := func() {
		if batch != nil {
			batch.Close()
		}
		cancel()
		rd.Close()
		wr.Close()
		b.Close()
		a.Close()
	}
	go func() {
		err := webCopy(dst, b)
		if batch != nil {
			batch.finish(err)
		}
		wr.CloseWithError(err)
		time.AfterFunc(5*time.Second, cancel)
	}()
	var inner net.Conn
	var handshakeFn func(context.Context) error
	handshake := make(chan error, 1)
	if cloudMode(d.mode) {
		c := tls.Client(a, d.tcp.Config.Clone())
		inner, handshakeFn = c, c.HandshakeContext
	} else {
		u, e := chromeUClient(a, d.tcp.Config, chromeALPN(d.mode))
		if e != nil {
			cleanup()
			return nil, fmt.Errorf("%s inner TLS: %w", d.mode, e)
		}
		inner, handshakeFn = u, u.HandshakeContext
	}
	go func() { handshake <- handshakeFn(deadline) }()
	tr := d.h2[(d.next.Add(1)-1)%uint64(len(d.h2))]
	resp, e := tr.RoundTrip(req)
	if e != nil {
		cleanup()
		if deadline.Err() != nil {
			e = deadline.Err()
		}
		return nil, fmt.Errorf("%s response headers: %w", d.mode, e)
	}
	if resp.StatusCode != 200 || rpc && invalidProtoResponse(resp.Header) {
		cleanup()
		resp.Body.Close()
		if cloudMode(d.mode) {
			return nil, edgeResponse(resp, req.URL.Path, "gRPC")
		}
		return nil, fmt.Errorf("HTTP/2 status %d%s", resp.StatusCode, rayID(resp))
	}
	var src io.Reader = resp.Body
	if rpc {
		src = &rpcReader{r: resp.Body}
	}
	go func() { webCopy(b, src); resp.Body.Close(); b.Close(); cancel() }()
	e = <-handshake
	if !stop() || e != nil {
		cleanup()
		if e == nil {
			e = context.DeadlineExceeded
		}
		return nil, fmt.Errorf("%s inner TLS%s: %w", d.mode, rayID(resp), e)
	}
	return inner, nil
}
func (d *linkDialer) dialExtra(ctx context.Context, addr string) (net.Conn, error) {
	var raw net.Conn
	var e error
	limit := 6 * time.Second
	if d.mode == "cf-grpc" {
		limit = 12 * time.Second
	}
	if attempt, ok := ctx.Value(attemptKey{}).(*edgeAttempt); ok {
		limit = min(limit, time.Until(attempt.end), 6*time.Second)
	}
	deadline, stop := context.WithTimeout(ctx, limit)
	defer stop()
	switch d.mode {
	case "icmp":
		if d.icmp == nil {
			return nil, errors.New("ICMP dialer unavailable")
		}
		raw, e = d.icmp.dial()
	case "game", "udp", "udp-hop":
		if d.mode == "udp-hop" {
			addr, e = hopAddr(addr, int((d.next.Add(1)-1)%3))
			if e != nil {
				return nil, e
			}
		}
		data, parity := fec(d.mode)
		u, err := kcp.DialWithOptions(addr, nil, data, parity)
		if err != nil {
			return nil, err
		}
		udpBuffers(u)
		tuneSession(d.mode, u)
		raw = &delayed{Conn: gameConn(d.mode, u)}
	case "http":
		raw, e = d.tcp.NetDialer.DialContext(deadline, "tcp4", addr)
		if e == nil {
			raw.SetDeadline(time.Now().Add(5 * time.Second))
			_, e = fmt.Fprintf(raw, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", addr, addr)
			if e == nil {
				raw, e = readConnectResponse(raw)
			}
			if e != nil {
				raw.Close()
			}
		}
	case "https", "h2c", "grpc", "cf-grpc":
		return d.h2Conn(ctx, deadline, addr)
	default:
		dial := websocket.Dialer{WriteBufferPool: &wsPool, WriteBufferSize: 32768, NetDialContext: d.webDial, HandshakeTimeout: 5 * time.Second, TLSClientConfig: d.outerTLS()}
		scheme, path := d.mode, "/link"
		if cloudMode(d.mode) {
			scheme = "wss"
		} else if d.mode == "wss" {
			dial.NetDialTLSContext = d.chromeDialTLS
		}
		if d.pairing {
			path = "/pair"
		}
		headers := http.Header{"User-Agent": []string{chromeUA}}
		if d.routeID != "" {
			headers.Set("X-Revlink-Route", d.routeID)
		}
		endpoint := scheme + "://" + addr + path
		if d.mode == "cf-ws" && !d.pairing && validRouteSelector(d.routeID) {
			endpoint += "?rvroute=" + d.routeID
		}
		ws, r, err := dial.DialContext(deadline, endpoint, headers)
		if err != nil {
			if r != nil {
				if cloudMode(d.mode) {
					err = edgeResponse(r, path, "WebSocket")
				} else {
					err = upgradeError(r, path, err)
				}
				r.Body.Close()
			}
			return nil, err
		}
		raw = wrapWS(ws)
	}
	if e != nil {
		return nil, e
	}
	c, e := d.clientHandshake(deadline, raw)
	if e != nil {
		raw.Close()
		return nil, e
	}
	c.SetDeadline(time.Time{})
	return c, nil
}

var wsPool sync.Pool

func h2Settings() *http.HTTP2Config {
	// 8 MiB per stream still covers ~600 Mbps at 100 ms RTT.
	stream, conn := 8<<20, 24<<20
	if constrained.Load() {
		stream, conn = 2<<20, 8<<20
	}
	return &http.HTTP2Config{MaxReceiveBufferPerStream: stream, MaxReceiveBufferPerConnection: conn, MaxReadFrameSize: 64 << 10, SendPingTimeout: 20 * time.Second, PingTimeout: 6 * time.Second}
}
func (d *linkDialer) prepareWeb(ctx context.Context) {
	if ctx.Done() != nil {
		context.AfterFunc(ctx, func() {
			if fallback := d.edgeFallback.Load(); fallback != nil {
				fallback.dialer.closeIdleWeb()
			}
		})
	}
	if d.mode != "https" && d.mode != "h2c" && d.mode != "grpc" && d.mode != "cf-grpc" {
		return
	}
	lanes := 2
	if (d.mode == "cf-grpc" || d.mode == "https") && !constrained.Load() {
		lanes = 4
	}
	for range lanes {
		proto := new(http.Protocols)
		if d.mode == "h2c" {
			proto.SetUnencryptedHTTP2(true)
		} else {
			proto.SetHTTP2(true)
		}
		tr := &http.Transport{ReadBufferSize: 16384, WriteBufferSize: 16384, Protocols: proto, HTTP2: h2Settings(), DialContext: d.webDial, TLSClientConfig: d.outerTLS(), TLSHandshakeTimeout: 6 * time.Second, IdleConnTimeout: 60 * time.Second}
		if !cloudMode(d.mode) && d.mode != "h2c" {
			tr.DialTLSContext = d.chromeDialTLS
		}
		d.h2 = append(d.h2, tr)
		context.AfterFunc(ctx, tr.CloseIdleConnections)
	}
}

func (d *linkDialer) chromeDialTLS(ctx context.Context, network, addr string) (net.Conn, error) {
	raw, e := d.webDial(ctx, network, addr)
	if e != nil {
		return nil, e
	}
	c, e := chromeHandshake(ctx, raw, d.tcp.Config, chromeALPN(d.mode))
	if e != nil {
		raw.Close()
		return nil, e
	}
	return &chromeConn{Conn: c, state: tlsState(c.ConnectionState())}, nil
}

func rayID(r *http.Response) string {
	id := r.Header.Get("CF-Ray")
	if len(id) == 0 || len(id) > 64 {
		return ""
	}
	for _, v := range id {
		if !(v >= '0' && v <= '9' || v >= 'a' && v <= 'z' || v >= 'A' && v <= 'Z' || v == '-') {
			return ""
		}
	}
	return " CF-Ray=" + id
}
func upgradeError(r *http.Response, path string, e error) error {
	hint := ""
	if r.StatusCode == 403 && rayID(r) != "" {
		hint = " Check WebSockets and Security Events."
	}
	return fmt.Errorf("WebSocket %s HTTP %d%s.%s %w", path, r.StatusCode, rayID(r), hint, e)
}

func fec(mode string) (int, int) {
	if mode == "game" {
		return 4, 1
	}
	return 0, 0
}
func tuneSession(mode string, c *kcp.UDPSession) {
	switch mode {
	case "game":
		c.SetStreamMode(true)
		c.SetWindowSize(64, 128)
		c.SetNoDelay(1, 10, 2, 0)
		c.SetACKNoDelay(true)
		c.SetWriteDelay(false)
		c.SetMtu(1200)
	case "icmp":
		c.SetStreamMode(true)
		c.SetWindowSize(icmpStart, icmpMax)
		c.SetNoDelay(1, 10, 2, 1)
		c.SetACKNoDelay(true)
		c.SetWriteDelay(false)
		c.SetMtu(icmpMTU)
	default:
		tune(c)
	}
}
func gameConn(mode string, c *kcp.UDPSession) net.Conn {
	switch mode {
	case "game":
		return c
	case "icmp":
		return &icmpPacer{UDPSession: c}
	default:
		return &pacedKCP{UDPSession: c}
	}
}
