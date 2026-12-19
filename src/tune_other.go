//go:build !linux

package main

import (
	"net"
	"syscall"
)

func tuneTCP(network, address string, r syscall.RawConn) error { return nil }
func linkTCP(a string) (net.Listener, error)                   { return net.Listen("tcp4", a) }
