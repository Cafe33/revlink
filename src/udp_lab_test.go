package main

import (
	"errors"
	kcp "github.com/xtaci/kcp-go/v5"
	"io"
	"net"
	"testing"
	"time"
)

type latePacket struct {
	b    []byte
	addr net.Addr
	due  time.Time
}
type labDelay struct {
	net.PacketConn
	packets chan latePacket
	end     chan struct{}
}

func (l *labDelay) WriteTo(p []byte, a net.Addr) (int, error) {
	select {
	case l.packets <- latePacket{append([]byte(nil), p...), a, time.Now().Add(38 * time.Millisecond)}:
		return len(p), nil
	case <-l.end:
		return 0, net.ErrClosed
	}
}
func (l *labDelay) run() {
	for {
		select {
		case <-l.end:
			return
		case packet := <-l.packets:
			time.Sleep(time.Until(packet.due))
			l.PacketConn.WriteTo(packet.b, packet.addr)
		}
	}
}
func TestUDPComparison(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	for _, old := range []bool{true, false} {
		t.Run(map[bool]string{true: "previous", false: "current"}[old], func(t *testing.T) {
			listener, e := kcp.ListenWithOptions("127.0.0.1:0", nil, 0, 0)
			if e != nil {
				t.Fatal(e)
			}
			defer listener.Close()
			base, e := net.ListenPacket("udp4", "127.0.0.1:0")
			if e != nil {
				t.Fatal(e)
			}
			defer base.Close()
			pipe := &labDelay{base, make(chan latePacket, 8192), make(chan struct{})}
			go pipe.run()
			defer close(pipe.end)
			a, e := kcp.NewConn2(listener.Addr(), nil, 0, 0, pipe)
			if e != nil {
				t.Fatal(e)
			}
			defer a.Close()
			tuneOne := func(c *kcp.UDPSession) {
				if old {
					c.SetStreamMode(true)
					c.SetWindowSize(2048, 2048)
					c.SetNoDelay(1, 10, 2, 0)
					c.SetACKNoDelay(true)
					c.SetMtu(1350)
				} else {
					tune(c)
				}
				c.SetDeadline(time.Now().Add(7 * time.Second))
			}
			{
				udpBuffers(listener)
				udpBuffers(base.(*net.UDPConn))
			}
			tuneOne(a)
			var sender io.Writer = a
			if !old {
				sender = &pacedKCP{UDPSession: a}
			}
			listener.SetDeadline(time.Now().Add(3 * time.Second))
			if _, e = a.Write([]byte{0}); e != nil {
				t.Fatal(e)
			}
			b, e := listener.AcceptKCP()
			if e != nil {
				t.Fatal(e)
			}
			defer b.Close()
			tuneOne(b)
			buf := make([]byte, 65536)
			if _, e = io.ReadFull(b, buf[:1]); e != nil {
				t.Fatal(e)
			}
			start := time.Now()
			b.SetReadDeadline(start.Add(2 * time.Second))
			done := make(chan struct{})
			defer func() { a.SetWriteDeadline(time.Now()); <-done }()
			go func() {
				defer close(done)
				block := make([]byte, 16384)
				for time.Since(start) < 2*time.Second {
					if _, e := sender.Write(block); e != nil {
						return
					}
				}
			}()
			n, e := io.Copy(io.Discard, b)
			if e != nil {
				var x net.Error
				if !errors.As(e, &x) || !x.Timeout() || time.Since(start) < 1900*time.Millisecond {
					t.Fatal(e)
				}
			}
			if n == 0 {
				t.Fatal("no data")
			}
			t.Logf("receiver %.2f Mbps", float64(n)*8/time.Since(start).Seconds()/1e6)
		})
	}
}
