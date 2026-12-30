package main

import (
	"context"
	"golang.org/x/sys/unix"
)

func routeKeys(ctx context.Context, hit func(byte)) func() {
	if !tty {
		return func() {}
	}
	old, e := unix.IoctlGetTermios(0, unix.TCGETS)
	if e != nil {
		return func() {}
	}
	t := *old
	t.Lflag &^= unix.ICANON | unix.ECHO
	t.Cc[unix.VMIN] = 0
	t.Cc[unix.VTIME] = 0
	if unix.IoctlSetTermios(0, unix.TCSETS, &t) != nil {
		return func() {}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		poll := []unix.PollFd{{Fd: 0, Events: unix.POLLIN}}
		for ctx.Err() == nil {
			n, e := unix.Poll(poll, 35)
			if e == unix.EINTR {
				continue
			}
			if e != nil {
				return
			}
			if n == 0 {
				continue
			}
			var b [1]byte
			if k, _ := unix.Read(0, b[:]); k != 1 {
				return
			}
			switch b[0] {
			case 's', 'S', 'q', 'Q':
				hit(b[0] | 32)
				return
			}
		}
	}()
	return func() { <-done; unix.IoctlSetTermios(0, unix.TCSETS, old) }
}
