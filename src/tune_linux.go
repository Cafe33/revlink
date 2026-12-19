package main

import (
	"context"
	"golang.org/x/sys/unix"
	"log"
	"net"
	"runtime"
	"sync"
	"syscall"
)

var reportTune sync.Once

func tuneTCP(network, address string, r syscall.RawConn) error {
	var status string
	err := r.Control(func(fd uintptr) {
		low := 128 << 10
		if runtime.GOMAXPROCS(0) <= 2 {
			low = 64 << 10
		} else if runtime.GOMAXPROCS(0) >= 8 {
			low = 256 << 10
		}
		for opt, v := range map[int]int{unix.TCP_NODELAY: 1, unix.TCP_NOTSENT_LOWAT: low, unix.TCP_USER_TIMEOUT: 30000} {
			if err := unix.SetsockoptInt(int(fd), unix.IPPROTO_TCP, opt, v); err != nil {
				status += " TCP option unavailable: " + err.Error()
			}
		}
		if e := unix.SetsockoptString(int(fd), unix.IPPROTO_TCP, unix.TCP_CONGESTION, "bbr"); e != nil {
			status += "BBR unavailable, keeping kernel default: " + e.Error()
			return
		}
		algo, e := unix.GetsockoptString(int(fd), unix.IPPROTO_TCP, unix.TCP_CONGESTION)
		if e == nil {
			status += "Link TCP congestion control: " + algo
		}
	})
	if err == nil {
		reportTune.Do(func() { log.Print(status) })
	}
	return nil
}
func linkTCP(a string) (net.Listener, error) {
	lc := net.ListenConfig{Control: tuneTCP}
	return lc.Listen(context.Background(), "tcp4", a)
}
