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
	return f.String("transport", "tcp", "tcp ws wss http https h2c reality bound gre ipip grpc udp udp-hop icmp")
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
func listenTransport(parent context.Context, mode, addr string, cfg *tls.Config, name string, token []byte, direct bool) (net.Listener, error) {
	if !validMode(mode) {
		return nil, errors.New("invalid transport")
	}
	cfg = cfg.Clone()
	cfg.DynamicRecordSizingDisabled = !cloudMode(mode)
	if cloudMode(mode) {
		if l, ok := parent.Value(sharedKey{}).(net.Listener); ok {
			return tls.NewListener(l, cfg), nil
		}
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
	if isICMP(mode) {
		err = l.startICMP(addr, cfg, token)
		if err != nil {
			l.Close()
			return nil, err
		}
		log.Printf("Link listener %s transport=%s", addr, mode)
		return l, nil
	}
	if isKCP(mode) || isWeb(mode) {
		if isKCP(mode) {
			err = l.startUDP(mode, addr, cfg)
		} else {
			err = l.startWeb(mode, addr, cfg, direct)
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
	var auto *sshAutoConfig
	if mode == "ssh32" || mode == "ssh22" {
		auto, e = autoSSH(token)
		if e != nil {
			ln.Close()
			cancel()
			return nil, e
		}
		l.tcp = ln
	} else {
		l.tcp = tls.NewListener(ln, cfg)
	}
	log.Printf("Link listener %s transport=%s", addr, mode)
	if l.tcp != nil {
		go func() {
			for {
				c, e := l.tcp.Accept()
				if e != nil {
					cancel()
					return
				}
				if auto != nil {
					go auto.accept(c, l, cfg)
				} else {
					l.deliver(c)
				}
			}
		}()
	}
	return l, nil
}

type linkDialer struct {
	autoSSH      *sshAutoConfig
	routeID      string
	pick         edgeChoice
	preferred    []string
	edgeStart    atomic.Uint32
	edgeFallback atomic.Pointer[fallbackEdge]
	edgeConnect  func(context.Context, string, string) (net.Conn, error)
	edgeHost     string
	edgePort     string
	pairing      bool

	real *realParams
	icmp *icmpClient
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
	t.Config.DynamicRecordSizingDisabled = !cloudMode(mode)
	d := &linkDialer{mode: mode, tcp: t}
	if mode == "ssh32" || mode == "ssh22" {
		a, e := autoSSH(token)
		if e != nil {
			return nil, e
		}
		d.autoSSH = a
		return d, nil
	}
	if isICMP(mode) {
		c, e := newICMPClient(peer, token)
		if e != nil {
			return nil, e
		}
		d.icmp = c
		attachICMPContext(ctx, c)
	}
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
		if _, ok := ctx.Value(bridgeContextKey{}).(bridgeConfig); ok {
			d.routeID = sharedID(token)
		}
		d.edgePort = port
		d.edgeHost, e = domain(h)
		if e != nil {
			return nil, e
		}
	}
	if cloudMode(mode) {
		if err := d.edgeSettings(ctx); err != nil {
			return nil, err
		}
	}
	d.prepareWeb(ctx)
	return d, nil
}
func (d *linkDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	if d.autoSSH != nil {
		return d.autoSSH.dial(ctx, d.tcp, network, addr)
	}
	if d.mode == "reality" {
		return d.dialReal(ctx, network, addr)
	}
	if cloudMode(d.mode) && d.edgeConnect == nil {
		return d.edgeDial(ctx, addr)
	}
	if isKCP(d.mode) || isWeb(d.mode) || isICMP(d.mode) {
		return d.dialExtra(ctx, addr)
	}
	return chromeDial(ctx, d.tcp.Config, d.tcp.NetDialer, network, addr, chromeALPN(d.mode))
}
