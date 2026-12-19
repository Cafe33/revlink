package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"

	"log"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
)

func transportFlag(f *flag.FlagSet) *string {
	return f.String("transport", "tcp", "tcp ws wss http https h2c reality bound gre ipip grpc udp udp-hop")
}

type linkListener struct {
	extra    []net.Listener
	ctx      context.Context
	cancel   context.CancelFunc
	tcp      net.Listener
	incoming chan net.Conn
	once     sync.Once
}

func (l *linkListener) Addr() net.Addr {
	if l.tcp != nil {
		return l.tcp.Addr()
	}
	if len(l.extra) > 0 {
		return l.extra[0].Addr()
	}
	return nil
}
func (l *linkListener) Close() error {
	l.once.Do(func() {
		l.cancel()
		for _, ln := range l.extra {
			ln.Close()
		}
		if l.tcp != nil {
			l.tcp.Close()
		}

	})
	return nil
}
func (l *linkListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.incoming:
		return c, nil
	case <-l.ctx.Done():
		return nil, net.ErrClosed
	}
}
func (l *linkListener) deliver(c net.Conn) {
	select {
	case l.incoming <- c:
	case <-l.ctx.Done():
		c.Close()
	}
}
func listenTransport(parent context.Context, mode, addr string, cfg *tls.Config, name string, token []byte) (net.Listener, error) {
	if !validMode(mode) {
		return nil, errors.New("invalid transport")
	}
	cfg = cfg.Clone()
	cfg.DynamicRecordSizingDisabled = true
	if cloudMode(mode) {
		h, ok := parent.Value(cfKey{}).(*edgeHub)
		if !ok {
			return nil, errors.New("Cloudflare origin required")
		}
		return h.listen(parent, mode, cfg), nil
	}
	ctx, cancel := context.WithCancel(parent)
	l := &linkListener{ctx: ctx, cancel: cancel, incoming: make(chan net.Conn)}
	var err error
	if mode == "reality" {
		params, e := makeReal(name, token)
		if e == nil {
			e = l.startReal(addr, cfg, params)
		}
		if e != nil {
			l.Close()
			return nil, e
		}
		return l, nil
	}
	if isKCP(mode) || isWeb(mode) {
		if isKCP(mode) {
			err = l.startUDP(mode, addr, cfg)
		} else {
			err = l.startWeb(mode, addr, cfg)
		}
		if err != nil {
			l.Close()
			return nil, err
		}
		log.Printf("Link listener %s transport=%s", addr, mode)
		return l, nil
	}
	ln, e := linkTCP(addr)
	if e != nil {
		cancel()
		return nil, e
	}
	l.tcp = tls.NewListener(ln, cfg)
	log.Printf("Link listener %s transport=%s", addr, mode)
	if l.tcp != nil {
		go func() {
			for {
				c, e := l.tcp.Accept()
				if e != nil {
					cancel()
					return
				}
				l.deliver(c)
			}
		}()
	}
	return l, nil
}

type linkDialer struct {
	edgeConnect func(context.Context, string, string) (net.Conn, error)
	edgeHost    string
	edgePort    string
	pairing     bool

	real *realParams
	next atomic.Uint64
	h2   []http.RoundTripper
	mode string
	tcp  tls.Dialer
}

func newLinkDialer(ctx context.Context, mode, peer string, t tls.Dialer, token []byte) (*linkDialer, error) {
	if !validMode(mode) {
		return nil, errors.New("invalid transport")
	}
	t.NetDialer.Control = tuneTCP
	t.Config = t.Config.Clone()
	t.Config.DynamicRecordSizingDisabled = true
	d := &linkDialer{mode: mode, tcp: t}
	if mode == "reality" {
		p, e := makeReal(t.Config.ServerName, token)
		if e != nil {
			return nil, e
		}
		d.real = p
	}
	if cloudMode(mode) {
		h, port, e := net.SplitHostPort(peer)
		if e != nil || !allowedEdge(mode, port) {
			return nil, errors.New("invalid Cloudflare port for transport")
		}
		d.edgePort = port
		d.edgeHost, e = domain(h)
		if e != nil {
			return nil, e
		}
	}
	d.prepareWeb(ctx)
	return d, nil
}
func (d *linkDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	if d.mode == "reality" {
		return d.dialReal(ctx, network, addr)
	}
	if isKCP(d.mode) || isWeb(d.mode) {
		return d.dialExtra(ctx, addr)
	}
	return d.tcp.DialContext(ctx, network, addr)
}
