package main

import (
	"context"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"errors"
	"golang.org/x/crypto/ssh"
	"net"
	"time"
)

type sshAutoConfig struct {
	server *ssh.ServerConfig
	client *ssh.ClientConfig
}
type sshStream struct {
	net.Conn
	ch   ssh.Channel
	done chan struct{}
}

func (s *sshStream) Read(b []byte) (int, error)  { return s.ch.Read(b) }
func (s *sshStream) Write(b []byte) (int, error) { return s.ch.Write(b) }
func autoSSH(token []byte) (*sshAutoConfig, error) {
	if len(token) < 16 {
		return nil, errors.New("missing pairing secret")
	}
	seed, e := hkdf.Key(sha256.New, token, nil, "revlink/ssh/host/v1", 32)
	if e != nil {
		return nil, e
	}
	key, e := ssh.NewSignerFromKey(ed25519.NewKeyFromSeed(seed))
	if e != nil {
		return nil, e
	}
	pass, e := hkdf.Key(sha256.New, token, nil, "revlink/ssh/client/v1", 32)
	if e != nil {
		return nil, e
	}
	srv := &ssh.ServerConfig{MaxAuthTries: 1, PasswordCallback: func(m ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
		if m.User() != "revlink" || subtle.ConstantTimeCompare(pass, p) != 1 {
			return nil, errors.New("authentication failed")
		}
		return nil, nil
	}}
	srv.AddHostKey(key)
	return &sshAutoConfig{srv, &ssh.ClientConfig{User: "revlink", HostKeyCallback: ssh.FixedHostKey(key.PublicKey()), Auth: []ssh.AuthMethod{ssh.Password(string(pass))}}}, nil
}
func (a *sshAutoConfig) accept(c net.Conn, l *linkListener, cfg *tls.Config) {
	c.SetDeadline(time.Now().Add(10 * time.Second))
	_, chs, req, e := ssh.NewServerConn(c, a.server)
	if e != nil {
		c.Close()
		return
	}
	go ssh.DiscardRequests(req)
	v, ok := <-chs
	if !ok || v.ChannelType() != "revlink" {
		c.Close()
		return
	}
	ch, r, e := v.Accept()
	if e != nil {
		c.Close()
		return
	}
	done := make(chan struct{})
	go func() { ssh.DiscardRequests(r); close(done) }()
	go func() {
		for x := range chs {
			x.Reject(ssh.Prohibited, "single channel")
		}
	}()
	c.SetDeadline(time.Time{})
	l.deliver(tls.Server(&sshStream{c, ch, done}, cfg))
}
func (a *sshAutoConfig) dial(ctx context.Context, d tls.Dialer, network, addr string) (net.Conn, error) {
	c, e := d.NetDialer.DialContext(ctx, network, addr)
	if e != nil {
		return nil, e
	}
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	cc, chs, req, e := ssh.NewClientConn(c, addr, a.client)
	if e != nil {
		c.Close()
		return nil, e
	}
	client := ssh.NewClient(cc, chs, req)
	ch, r, e := client.OpenChannel("revlink", nil)
	if e != nil {
		c.Close()
		return nil, e
	}
	done := make(chan struct{})
	go func() { ssh.DiscardRequests(r); close(done) }()
	t := tls.Client(&sshStream{c, ch, done}, d.Config)
	if e = t.HandshakeContext(ctx); e != nil {
		c.Close()
		return nil, e
	}
	c.SetDeadline(time.Time{})
	return t, nil
}

// SSH still needs to send window updates after TLS close_notify.
func (s *sshStream) SetWriteDeadline(t time.Time) error {
	if !t.IsZero() && !t.After(time.Now()) {
		return s.Conn.SetWriteDeadline(time.Time{})
	}
	return s.Conn.SetWriteDeadline(t)
}

func (s *sshStream) Close() error {
	s.Conn.SetDeadline(time.Now().Add(time.Second))
	if s.ch.Close() == nil {
		select {
		case <-s.done:
		case <-time.After(time.Second):
		}
	}
	return s.Conn.Close()
}
