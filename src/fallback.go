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
	"strconv"
	"syscall"
	"time"
)

type fallbackKey struct{}
type edgeClient struct {
	net.Conn
	ip net.IP
}

func (c edgeClient) RemoteAddr() net.Addr { return &net.TCPAddr{IP: c.ip} }
func (p pair) validFallback() bool {
	n, e := domain(p.FallbackHost)
	return e == nil && n == p.FallbackHost && p.Split && p.Iran != "" && !p.cloud() && !p.hasIranCDN(n) && allowedEdge("cf-ws", strconv.Itoa(p.FallbackPort))
}
func (p pair) openFallback(ctx context.Context) (context.Context, func(), error) {
	ln, e := net.Listen("tcp4", ":"+strconv.Itoa(p.FallbackPort))
	if e != nil {
		return nil, nil, e
	}
	release := permitCloud(ctx, p.FallbackPort)
	h := newHub(p.FallbackHost)
	h.control.port = p.FallbackPort
	srv := &http.Server{Handler: trustedOrigin(h), HTTP2: h2Settings(), TLSConfig: h.originTLS(), ReadHeaderTimeout: 6 * time.Second, IdleTimeout: 90 * time.Second}
	go srv.ServeTLS(edgeOnly{ln}, "", "")
	return context.WithValue(ctx, fallbackKey{}, h), func() { srv.Close(); ln.Close(); h.control.Close(); release() }, nil
}

type edgeIPKey struct{}

func trustedOrigin(h *edgeHub) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/pair" || r.URL.Path == rpcPair {
			ip := net.ParseIP(r.Header.Get("CF-Connecting-IP")).To4()
			if ip == nil || !edgeAddr(r.RemoteAddr) {
				http.Error(w, "invalid origin source", 403)
				return
			}
			r = r.WithContext(context.WithValue(r.Context(), edgeIPKey{}, ip))
		}
		h.ServeHTTP(w, r)
	})
}
func networkFailure(e error) bool {
	var cert *tls.CertificateVerificationError
	var invalid x509.CertificateInvalidError
	if errors.As(e, &cert) || errors.As(e, &invalid) {
		return false
	}
	var op *net.OpError
	return errors.Is(e, io.EOF) || errors.Is(e, io.ErrUnexpectedEOF) || errors.Is(e, syscall.ECONNRESET) || errors.Is(e, syscall.EPIPE) || errors.Is(e, context.DeadlineExceeded) || errors.As(e, &op) && (op.Op == "dial" || op.Timeout())
}
func (p *pair) beginScope(scope probeScope) error {
	if scope == probeCDN {
		fmt.Println("  CDN-only pairing / no direct TCP or ICMP required")
		return p.beginCDNOnly(func(ctx context.Context, q pair) error {
			return q.callCtx(ctx, selection{Mode: "pause"})
		})
	}
	return p.begin()
}
func (p *pair) begin() error {
	if p.CDNPair {
		return p.beginCDNCapable(func(ctx context.Context, q pair) error { return q.callCtx(ctx, selection{Mode: "pause"}) })
	}
	return p.beginWith(func(q pair) error { return q.call(selection{Mode: "pause"}) })
}
func (p *pair) beginWith(call func(pair) error) error {
	e := call(*p)
	if !networkFailure(e) || p.Iran == "" || p.viaCF {
		return e
	}
	if !p.back {
		fmt.Printf("  Direct failed: %v\n  Waiting for Kharej -> Iran TCP %d\n", e, p.Base)
		p.back = true
		e = call(*p)
		if !networkFailure(e) {
			return e
		}
	}
	if !p.validFallback() {
		return fmt.Errorf("%w; backup unavailable, generate a new code with a Kharej Cloudflare hostname", e)
	}
	if time.Now().Unix() >= p.Until {
		return errors.New("pairing expired")
	}
	fmt.Printf("  Callback failed: %v\n  Cloudflare pairing %s:%d\n", e, p.FallbackHost, p.FallbackPort)
	p.back = false
	p.viaCF = true
	p.domainName = p.FallbackHost
	if err := call(*p); err != nil {
		return fmt.Errorf("Cloudflare pairing: %w", err)
	}
	fmt.Println("  Cloudflare paired / Cloudflare tests only")
	return nil
}
