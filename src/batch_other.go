//go:build !linux

package main

import "net"

func cpuMicros() int64                               { return 0 }
func tcpCopy(net.Conn, *trackedWriter) (bool, error) { return false, nil }
