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
	"net/http/httptrace"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

type edgeStatus struct {
	code   int
	detail string
}

func (e *edgeStatus) Error() string { return e.detail }
func edgeResponse(r *http.Response, path, protocol string) error {
	text := fmt.Sprintf("%s %s HTTP %d%s", protocol, path, r.StatusCode, rayID(r))
	if r.StatusCode == 403 {
		text += " / access denied; no IP retry."
		if strings.EqualFold(r.Header.Get("Cf-Mitigated"), "challenge") {
			text += " Cloudflare challenge indicated by Cf-Mitigated."
		} else {
			text += " Possible causes: " + protocol + " disabled, access policy, WAF or origin denial."
		}
		text += " Check Network > " + protocol + " and Security Events by Ray ID. Exact rule unavailable from status alone."
	} else if r.StatusCode == 200 {
		text += " / invalid relay response"
	}
	return &edgeStatus{r.StatusCode, text}
}
func deniedEdge(err error) bool {
	var s *edgeStatus
	return errors.As(err, &s) && s.code == 403
}
func canRetryEdge(e error) bool {
	var status *edgeStatus
	if errors.As(e, &status) {
		return status.code >= 502 && status.code <= 504
	}
	var cert *tls.CertificateVerificationError
	var invalid x509.CertificateInvalidError
	var host x509.HostnameError
	var authority x509.UnknownAuthorityError
	var ech *tls.ECHRejectionError
	if errors.Is(e, context.Canceled) || errors.As(e, &cert) || errors.As(e, &invalid) || errors.As(e, &host) || errors.As(e, &authority) || errors.As(e, &ech) {
		return false
	}
	var n net.Error
	if errors.As(e, &n) && n.Timeout() {
		return true
	}
	for _, cause := range []error{io.EOF, io.ErrUnexpectedEOF, net.ErrClosed, syscall.ECONNRESET, syscall.ECONNREFUSED, syscall.EPIPE, syscall.ENETUNREACH, syscall.EHOSTUNREACH, context.DeadlineExceeded} {
		if errors.Is(e, cause) {
			return true
		}
	}
	// Only transient TLS failures. Certificate, ECH and pin failures stay terminal.
	return strings.Contains(e.Error(), "tls: internal error") || strings.Contains(e.Error(), "tls: handshake failure")
}

type attemptKey struct{}
type edgeAttempt struct {
	ip  atomic.Pointer[string]
	end time.Time
}

func (a *edgeAttempt) record(c net.Conn) {
	if host, _, e := net.SplitHostPort(c.RemoteAddr().String()); e == nil {
		a.ip.Store(&host)
	}
}

type edgeTry func(context.Context, string) (net.Conn, error)

func tryEdges(ctx context.Context, ips []string, first int, run edgeTry) (net.Conn, error) {
	if _, e := requireEdges(ips); e != nil {
		return nil, e
	}
	end := time.Now().Add(18 * time.Second)
	seen := map[string]bool{}
	var last error = context.DeadlineExceeded
	// First attempt may use an existing HTTP/2 connection or a faster TCP runner-up.
	for i := -1; i < len(ips) && len(seen) < 3; i++ {
		ip := ips[(first+max(0, i))%len(ips)]
		if seen[ip] {
			continue
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if time.Until(end) <= 0 {
			break
		}
		if len(seen) > 0 {
			timer := time.NewTimer(time.Duration(len(seen)) * 120 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-timer.C:
			}
		}
		att := &edgeAttempt{end: end}
		cx := context.WithValue(ctx, attemptKey{}, att)
		cx = httptrace.WithClientTrace(cx, &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) { att.record(info.Conn) }})
		selected := ""
		if len(seen) > 0 {
			selected = ip
		}
		c, e := run(cx, selected)
		if e == nil {
			return c, nil
		}
		if c != nil {
			c.Close()
		}
		if actual := att.ip.Load(); actual != nil {
			ip = *actual
		}
		seen[ip] = true
		last = fmt.Errorf("edge %s (attempt %d): %w", ip, len(seen), e)
		if !canRetryEdge(e) {
			break
		}
	}
	return nil, last
}
func (d *linkDialer) edgeDial(ctx context.Context, addr string) (net.Conn, error) {
	ips := d.pick.IPs
	if len(ips) == 0 {
		list, e := liveEdges(ctx, d.edgeHost)
		if e != nil {
			return nil, e
		}
		ips = prioritize(list, d.preferred)
	}
	if len(ips) == 0 {
		return nil, errors.New("no edge candidates")
	}
	first := int(d.edgeStart.Load()) % len(ips)
	return tryEdges(ctx, ips, first, func(cx context.Context, ip string) (net.Conn, error) {
		if ip == "" {
			return d.dialExtra(cx, addr)
		}
		// Separate transport: never reuse a pooled H2 connection to the failed IP.
		child := &linkDialer{mode: d.mode, edgeHost: d.edgeHost, edgePort: d.edgePort, pairing: d.pairing, tcp: d.tcp, pick: edgeChoice{IPs: []string{ip}, ECH: d.pick.ECH}}

		child.prepareWeb(context.Background())
		conn, err := child.dialExtra(cx, addr)
		defer func() {
			for _, rt := range child.h2 {
				rt.(*http.Transport).CloseIdleConnections()
			}
		}()
		if err != nil {
			return nil, err
		}
		// Keep the concrete TLS connection for the inner protocol.
		for i, v := range ips {
			if v == ip {
				d.edgeStart.Store(uint32(i))
				break
			}
		}
		return conn, nil
	})
}
