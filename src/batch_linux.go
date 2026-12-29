package main

import (
	"golang.org/x/sys/unix"
	"io"
	"net"
	"syscall"
)

func cpuMicros() int64 {
	var u unix.Rusage
	if unix.Getrusage(unix.RUSAGE_SELF, &u) != nil {
		return 0
	}
	return u.Utime.Nano()/1000 + u.Stime.Nano()/1000
}

// Only bare TCP sockets. Never unwrap a TLS or framed transport.
// Borrow a slab on readiness and give it back before waiting for more input.
type tcpBatch struct {
	raw   syscall.RawConn
	buf   scratch
	n     int
	e     error
	read  func(uintptr) bool
	small bool
}

func (r *tcpBatch) ready(fd uintptr) bool {
	if r.buf.p == nil {
		if !r.small {
			r.buf.p = borrowPayload()
		}
		if r.buf.p == nil {
			r.buf = acquireScratch()
		}
	}
	for {
		n, e := unix.Read(int(fd), *r.buf.p)
		if e == unix.EINTR {
			continue
		}
		if e == unix.EAGAIN {
			r.buf.put()
			return false
		}
		if n == 0 && e == nil {
			e = io.EOF
		}
		// A stream read already batches queued segments up to len(buf).
		// Never speculatively consume a subsequent reset or EOF.
		r.n, r.e = max(n, 0), e
		return true
	}
}
func tcpCopy(src net.Conn, w *trackedWriter) (bool, error) {
	if a, ok := src.(*attempt45); ok {
		src = a.Conn
	}
	if c, ok := src.(*customerSession); ok {
		src = c.TCPConn
	}
	tcp, ok := src.(*net.TCPConn)
	if !ok {
		return false, nil
	}
	raw, e := tcp.SyscallConn()
	if e != nil {
		return false, nil
	}
	r := tcpBatch{raw: raw}
	r.read = r.ready
	defer func() {
		if r.buf.p != nil {
			r.buf.put()
		}
	}()
	for {
		if e := r.raw.Read(r.read); e != nil {
			return true, e
		}
		if r.n > 0 {
			n, e := w.Write((*r.buf.p)[:r.n])
			if e != nil {
				return true, e
			}
			if n != r.n {
				return true, io.ErrShortWrite
			}
			// Avoid slab accounting and oversized reads when tiny messages arrive after idle.
			if n <= 2048 {
				r.small = true
			} else if n >= 3072 {
				r.small = false
				if len(*r.buf.p) == 4096 {
					r.buf.adjust(n)
				}
			}
		}
		if r.e == io.EOF {
			return true, nil
		}
		if r.e != nil {
			return true, r.e
		}
	}
}
