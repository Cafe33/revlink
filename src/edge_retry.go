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
	if r.StatusCode == 404 {
		switch r.Header.Get("X-Revlink-Error") {
		case "route-not-registered":
			text += " / origin reached: route not registered; check shared origin and paired service"
		case "invalid-route-selector":
			text += " / origin reached: invalid or conflicting route selector"
		}
	}
	if protocol == "gRPC" && r.StatusCode == 400 && r.Header.Get("X-Revlink-Error") == "origin-http2-required" {
		text += " / CDN reached origin without HTTP/2; check HTTP/2 to origin and bidirectional gRPC streaming"
	} else if protocol == "gRPC" && r.StatusCode == 200 {
		text += fmt.Sprintf(" / invalid relay response: Content-Type=%.90q grpc-status=%.16q; check gRPC streaming to origin", r.Header.Get("Content-Type"), r.Header.Get("Grpc-Status"))
	} else if r.StatusCode == 403 {
		text += " / access denied; no IP retry."
		if strings.EqualFold(r.Header.Get("Cf-Mitigated"), "challenge") {
			text += " Cloudflare challenge indicated by Cf-Mitigated."
		} else {
			text += " Possible causes: " + protocol + " disabled, access policy, WAF or origin denial."
		}
		text += " Check Network > " + protocol + " and Security Events by Ray ID. Exact rule unavailable from status alone."
	} else {
		switch r.StatusCode {
		case 200:
			text += " / invalid relay response"
		case 429:
			text += " / rate limited; check rate-limit events for this hostname"
		case 521, 522, 523, 524:
			text += " / origin connectivity; verify the origin DNS target, listener on the selected port and firewall"
		case 525, 526:
			text += " / origin TLS; check origin certificate and Cloudflare SSL/TLS mode"
		}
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
	maxAttempts := 3
	arvan := isArvanAddresses(ips)
	if arvan {
		maxAttempts = len(ips)
		end = time.Now().Add(30 * time.Second)
	}
	seen := map[string]bool{}
	var last error = context.DeadlineExceeded
	// First attempt may use an existing HTTP/2 connection or a faster TCP runner-up.
	for i := -1; i < len(ips) && len(seen) < maxAttempts; i++ {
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
			delay := time.Duration(len(seen)) * 120 * time.Millisecond
			if arvan {
				delay = 80 * time.Millisecond
			}
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-timer.C:
			}
		}
		attemptEnd := end
		if arvan {
			// Give later candidates a fair share of the caller's time budget,
			// including when the first TCP connection succeeds but WSS stalls.
			overall := end
			if deadline, ok := ctx.Deadline(); ok && deadline.Before(overall) {
				overall = deadline
			}
			budget := time.Until(overall) / time.Duration(max(1, maxAttempts-len(seen)))
			attemptEnd = time.Now().Add(min(6*time.Second, max(500*time.Millisecond, budget)))
			if attemptEnd.After(overall) {
				attemptEnd = overall
			}
		}
		att := &edgeAttempt{end: attemptEnd}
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

type fallbackEdge struct {
	ip     string
	dialer *linkDialer
}

func (d *linkDialer) edgeDial(ctx context.Context, addr string) (net.Conn, error) {
	ips, e := d.edgeCandidates(ctx)
	if e != nil {
		return nil, e
	}
	if len(ips) == 0 {
		return nil, errors.New("no edge candidates")
	}
	first := int(d.edgeStart.Load()) % len(ips)
	return tryEdges(ctx, ips, first, func(cx context.Context, ip string) (net.Conn, error) {
		fallback := d.edgeFallback.Load()
		if ip == "" {
			if fallback != nil && fallback.ip == ips[first] {
				return fallback.dialer.dialExtra(cx, addr)
			}
			return d.dialExtra(cx, addr)
		}
		if fallback != nil && fallback.ip == ip {
			return fallback.dialer.dialExtra(cx, addr)
		}
		// Isolate the retry from pooled connections to the failed address.
		child := &linkDialer{
			mode: d.mode, routeID: d.routeID, edgeHost: d.edgeHost,
			edgePort: d.edgePort, pairing: d.pairing, tcp: d.tcp,
			pick: edgeChoice{IPs: []string{ip}, ECH: d.pick.ECH},
		}
		child.prepareWeb(context.Background())
		conn, err := child.dialExtra(cx, addr)
		if err != nil {
			child.closeIdleWeb()
			return nil, err
		}
		if old := d.edgeFallback.Swap(&fallbackEdge{ip, child}); old != nil {
			old.dialer.closeIdleWeb()
		}
		for i, v := range ips {
			if v == ip {
				d.edgeStart.Store(uint32(i))
				break
			}
		}
		return conn, nil
	})
}

func (d *linkDialer) closeIdleWeb() {
	for _, rt := range d.h2 {
		rt.(*http.Transport).CloseIdleConnections()
	}
}
