package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	utls "github.com/refraction-networking/utls"
	reality "github.com/xtls/reality"
	"net"
	"time"
)

// The paired endpoints already share a uniformly random session token.
// Derive dedicated X25519 and short ID material. Inner TLS retains pin verification.
type realParams struct {
	name string
	key  *ecdh.PrivateKey
	id   [8]byte
}

func makeReal(name string, token []byte) (*realParams, error) {
	name, e := normalizeSNI(name)
	if e != nil || name == "" {
		return nil, errors.New("REALITY requires a valid DNS hostname as SNI")
	}
	if len(token) != 32 {
		return nil, errors.New("invalid pairing secret")
	}
	seed, e := hkdf.Key(sha256.New, token, nil, "RevLink REALITY v1/"+name, 40)
	if e != nil {
		return nil, e
	}
	k, e := ecdh.X25519().NewPrivateKey(seed[:32])
	if e != nil {
		return nil, e
	}
	return &realParams{name, k, [8]byte(seed[32:])}, nil
}
func (l *linkListener) startReal(addr string, cfg *tls.Config, p *realParams) error {
	// Never send rejected clients to the supplied DNS name. Use a local TLS endpoint.
	target, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	l.extra = append(l.extra, target)
	tc := cfg.Clone()
	tc.SessionTicketsDisabled = true
	tc.NextProtos = []string{"h2", "http/1.1"}
	go func() {
		for {
			raw, e := target.Accept()
			if e != nil {
				return
			}
			go func() {
				defer raw.Close()
				raw.SetDeadline(time.Now().Add(handshakeLimit))
				c := tls.Server(raw, tc)
				if c.HandshakeContext(l.ctx) == nil {
					var buf [1]byte
					c.Read(buf[:])
				}
			}()
		}
	}()
	ln, e := linkTCP(addr)
	if e != nil {
		return e
	}
	l.tcp = ln
	dest := target.Addr().String()
	d := &net.Dialer{Timeout: handshakeLimit}
	rc := &reality.Config{SessionTicketsDisabled: true, Type: "tcp", Dest: dest, DialContext: d.DialContext, PrivateKey: p.key, ServerNames: map[string]bool{p.name: true}, ShortIds: map[[8]byte]bool{p.id: true}, MaxTimeDiff: 2 * time.Minute}
	// Both TLS layers at the local target disable tickets.
	for _, a := range []string{"0", "1", "2"} {
		reality.GlobalPostHandshakeRecordsLens.Store(dest+" "+p.name+" "+a, []int{})
	}
	reality.DetectPostHandshakeRecordsLens(rc)
	slots := make(chan struct{}, 128)
	go func() {
		defer l.cancel()
		for {
			raw, e := ln.Accept()
			if e != nil {
				return
			}
			select {
			case slots <- struct{}{}:
			default:
				raw.Close()
				continue
			}
			go func() {
				defer func() { <-slots }()
				raw.SetDeadline(time.Now().Add(handshakeLimit))
				stop := context.AfterFunc(l.ctx, func() { raw.Close() })
				defer stop()
				outer, e := reality.Server(l.ctx, raw, rc)
				if e != nil {
					raw.Close()
					return
				}
				raw.SetDeadline(time.Time{})
				l.deliver(tls.Server(outer, cfg))
			}()
		}
	}()
	return nil
}
func (d *linkDialer) dialReal(ctx context.Context, network, addr string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, handshakeLimit)
	defer cancel()
	raw, e := d.tcp.NetDialer.DialContext(ctx, network, addr)
	if e != nil {
		return nil, e
	}
	ok := false
	defer func() {
		if !ok {
			raw.Close()
		}
	}()
	p := d.real
	var auth []byte
	outer := utls.UClient(raw, &utls.Config{MinVersion: utls.VersionTLS13, ServerName: p.name, SessionTicketsDisabled: true, InsecureSkipVerify: true,
		VerifyPeerCertificate: func(chain [][]byte, _ [][]*x509.Certificate) error {
			if len(chain) == 0 || len(auth) != 32 {
				return errors.New("missing REALITY proof")
			}
			leaf, e := x509.ParseCertificate(chain[0])
			if e != nil {
				return e
			}
			pub, isEd := leaf.PublicKey.(ed25519.PublicKey)
			mac := hmac.New(sha512.New, auth)
			mac.Write(pub)
			if !isEd || !hmac.Equal(mac.Sum(nil), leaf.Signature) {
				return errors.New("REALITY peer authentication failed")
			}
			return nil
		}}, utls.HelloChrome_Auto)
	if e = outer.BuildHandshakeState(); e != nil {
		return nil, e
	}
	h := outer.HandshakeState.Hello
	ks := outer.HandshakeState.State13.KeyShareKeys
	if h == nil || ks == nil || len(h.Raw) < 71 || h.Raw[38] != 32 || len(h.Random) != 32 {
		return nil, errors.New("unsupported REALITY ClientHello")
	}
	ephemeral := ks.Ecdhe
	if ephemeral == nil {
		ephemeral = ks.MlkemEcdhe
	}
	if ephemeral == nil {
		return nil, errors.New("missing TLS key share")
	}
	shared, e := ephemeral.ECDH(p.key.PublicKey())
	if e != nil {
		return nil, e
	}
	auth, e = hkdf.Key(sha256.New, shared, h.Random[:20], "REALITY", 32)
	if e != nil {
		return nil, e
	}
	block, e := aes.NewCipher(auth)
	if e != nil {
		return nil, e
	}
	box, e := cipher.NewGCM(block)
	if e != nil {
		return nil, e
	}
	var meta [16]byte
	meta[0] = 4
	meta[1] = 2
	meta[2] = 3
	binary.BigEndian.PutUint32(meta[4:], uint32(time.Now().Unix()))
	copy(meta[8:], p.id[:])
	clear(h.Raw[39:71])
	h.SessionId = box.Seal(nil, h.Random[20:], meta[:], h.Raw)
	copy(h.Raw[39:71], h.SessionId)
	if e = outer.HandshakeContext(ctx); e != nil {
		return nil, e
	}
	inner := tls.Client(outer, d.tcp.Config.Clone())
	if e = inner.HandshakeContext(ctx); e != nil {
		return nil, e
	}
	ok = true
	return inner, nil
}
