package main

import (
	"context"
	"crypto/tls"
	"net"

	utls "github.com/refraction-networking/utls"
)

// Chrome-like ClientHello for every TLS link we originate, so a passive
// middlebox cannot tell RevLink's Go TLS stack apart from a browser.
const chromeUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/133.0.0.0 Safari/537.36"

func chromeALPN(mode string) []string {
	if mode == "wss" {
		return []string{"http/1.1"}
	}
	return []string{"h2", "http/1.1"}
}

func chromeConfig(base *tls.Config, alpn []string) *utls.Config {
	if base == nil {
		base = &tls.Config{MinVersion: tls.VersionTLS13}
	}
	c := &utls.Config{
		ServerName:         base.ServerName,
		InsecureSkipVerify: base.InsecureSkipVerify,
		MinVersion:         base.MinVersion,
		MaxVersion:         base.MaxVersion,
		RootCAs:            base.RootCAs,
		NextProtos:         alpn,
	}
	if base.VerifyPeerCertificate != nil {
		c.VerifyPeerCertificate = base.VerifyPeerCertificate
	}
	if base.VerifyConnection != nil {
		verify := base.VerifyConnection
		c.VerifyConnection = func(s utls.ConnectionState) error {
			return verify(tlsState(s))
		}
	}
	return c
}

func tlsState(s utls.ConnectionState) tls.ConnectionState {
	return tls.ConnectionState{
		Version:                     s.Version,
		HandshakeComplete:           s.HandshakeComplete,
		DidResume:                   s.DidResume,
		CipherSuite:                 s.CipherSuite,
		NegotiatedProtocol:          s.NegotiatedProtocol,
		NegotiatedProtocolIsMutual:  s.NegotiatedProtocolIsMutual,
		ServerName:                  s.ServerName,
		PeerCertificates:            s.PeerCertificates,
		VerifiedChains:              s.VerifiedChains,
		SignedCertificateTimestamps: s.SignedCertificateTimestamps,
		OCSPResponse:                s.OCSPResponse,
	}
}

func chromeHandshake(ctx context.Context, raw net.Conn, base *tls.Config, alpn []string) (*utls.UConn, error) {
	c, e := chromeUClient(raw, base, alpn)
	if e != nil {
		return nil, e
	}
	if e := c.HandshakeContext(ctx); e != nil {
		return nil, e
	}
	return c, nil
}

// chromeUClient applies the Chrome parrot but disables its renegotiation
// support: the extension is still sent, while TLS keying-material export
// stays available for the bound transport.
func chromeUClient(raw net.Conn, base *tls.Config, alpn []string) (*utls.UConn, error) {
	spec, e := utls.UTLSIdToSpec(utls.HelloChrome_Auto)
	if e != nil {
		return nil, e
	}
	for _, ext := range spec.Extensions {
		if r, ok := ext.(*utls.RenegotiationInfoExtension); ok {
			r.Renegotiation = utls.RenegotiateNever
		}
	}
	c := utls.UClient(raw, chromeConfig(base, alpn), utls.HelloCustom)
	if e := c.ApplyPreset(&spec); e != nil {
		return nil, e
	}
	return c, nil
}

// chromeConn carries the negotiated state for net/http's HTTP/2 detection.
type chromeConn struct {
	net.Conn
	state tls.ConnectionState
}

func (c *chromeConn) ConnectionState() tls.ConnectionState { return c.state }

func chromeDial(ctx context.Context, base *tls.Config, nd *net.Dialer, network, addr string, alpn []string) (net.Conn, error) {
	if nd == nil {
		nd = &net.Dialer{}
	}
	raw, e := nd.DialContext(ctx, network, addr)
	if e != nil {
		return nil, e
	}
	c, e := chromeHandshake(ctx, raw, base, alpn)
	if e != nil {
		raw.Close()
		return nil, e
	}
	return c, nil
}

// clientHandshake keeps Go TLS inside Cloudflare (already hidden by the edge)
// and uses the Chrome fingerprint on every direct link.
func (d *linkDialer) clientHandshake(ctx context.Context, raw net.Conn) (net.Conn, error) {
	if cloudMode(d.mode) {
		c := tls.Client(raw, d.tcp.Config.Clone())
		if e := c.HandshakeContext(ctx); e != nil {
			return nil, e
		}
		return c, nil
	}
	return chromeHandshake(ctx, raw, d.tcp.Config, chromeALPN(d.mode))
}

// uTLS also returns at most one decrypted TLS record per Read.
func isChromeTCP(c net.Conn) bool {
	_, ok := c.(*utls.UConn)
	return ok
}
