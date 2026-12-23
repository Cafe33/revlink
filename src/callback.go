package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"

	"net"

	"strconv"
	"time"
)

type bindKey struct{}

func bindControl(ctx context.Context) net.IP {
	if ip, ok := ctx.Value(bindKey{}).(string); ok {
		return net.ParseIP(ip)
	}
	return nil
}
func publicIran(ip string) bool {
	a := net.ParseIP(ip)
	return goodIP(ip) && !a.IsPrivate() && !(a.To4()[0] == 100 && a.To4()[1] >= 64 && a.To4()[1] < 128)
}
func (p pair) offer(ctx context.Context, handle func(net.Conn)) {
	addr := net.JoinHostPort(p.Iran, strconv.Itoa(p.Base))
	d := net.Dialer{Timeout: 2500 * time.Millisecond}
	if ip, ok := ctx.Value(bindKey{}).(string); ok {
		d.LocalAddr = &net.TCPAddr{IP: net.ParseIP(ip)}
	}
	wait := time.Second
	for ctx.Err() == nil && time.Now().Unix() < p.Until {
		raw, e := d.DialContext(ctx, "tcp4", addr)
		if e == nil {
			handle(raw)
			wait = 250 * time.Millisecond
		} else {
			wait = min(3*time.Second, wait+500*time.Millisecond)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}
func (p pair) receive(d tls.Dialer) (net.Conn, error) {
	ip := "0.0.0.0"
	if net.ParseIP(p.Iran).IsLoopback() {
		ip = p.Iran
	}
	l, e := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.ParseIP(ip), Port: p.Base})
	if e != nil {
		return nil, e
	}
	defer l.Close()
	if p.Split && publicIran(p.IP) {
		fw, cleanup := trialFirewall(context.Background())
		defer cleanup()
		defer permitLink(fw, p.IP, p.Base, "control", p.Pin, true)()
	}
	deadline := time.Now().Add(14 * time.Second)
	l.SetDeadline(deadline)
	for {
		raw, e := l.AcceptTCP()
		if e != nil {
			return nil, fmt.Errorf("no callback to Iran TCP %d from %s: %w", p.Base, p.IP, e)
		}
		if !raw.RemoteAddr().(*net.TCPAddr).IP.Equal(net.ParseIP(p.IP)) {
			raw.Close()
			continue
		}
		c, e := chromeHandshake(context.Background(), raw, d.Config, []string{"h2", "http/1.1"})
		if e != nil {
			raw.Close()
			return nil, fmt.Errorf("callback TLS: %w", e)
		}
		return c, nil
	}
}
func (p *pair) begin() error {
	init := selection{Mode: "pause"}
	e := p.call(init)
	if e == nil {
		return nil
	}
	var op *net.OpError
	if p.back || p.Iran == "" || !errors.As(e, &op) || op.Op != "dial" {
		return e
	}
	fmt.Printf("  Direct TCP failed / %v\n  Waiting for Kharej -> Iran TCP %d\n", e, p.Base)
	p.back = true
	return p.call(init)
}
