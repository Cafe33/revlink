package main

import (
	"net"
	"net/netip"
	"strings"
)

// https://www.arvancloud.ir/en/ips.txt
var reverseNets = func() []netip.Prefix {
	n := append([]netip.Prefix(nil), edgeNets...)
	for _, v := range strings.Fields("185.143.232.0/22 188.229.116.16/30 94.101.182.0/27 2.144.3.128/28 37.32.16.0/27 37.32.17.0/27 37.32.18.0/27 37.32.19.0/27 185.215.232.0/22 178.131.120.48/28 94.101.183.0/28 78.157.36.112/28 95.38.61.80/28 193.24.119.0/29") {
		n = append(n, netip.MustParsePrefix(v))
	}
	return n
}()

func cdnAddr(a string) bool {
	addr, e := netip.ParseAddrPort(a)
	if e != nil {
		return false
	}
	for _, p := range reverseNets {
		if p.Contains(addr.Addr().Unmap()) {
			return true
		}
	}
	return false
}

type cdnOnly struct{ net.Listener }

func (l cdnOnly) Accept() (net.Conn, error) {
	for {
		c, e := l.Listener.Accept()
		if e != nil {
			return nil, e
		}
		if cdnAddr(c.RemoteAddr().String()) {
			return c, nil
		}
		c.Close()
	}
}
