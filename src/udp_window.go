package main

import (
	kcp "github.com/xtaci/kcp-go/v5"
	"sync"
	"time"
)

// One controller per session. Keep the receiver's advertised window stable.
// Limit the sender by smoothed delay, application demand and write stalls.
type pacedKCP struct {
	*kcp.UDPSession
	mu               sync.Mutex
	win, base, bytes int
	last             time.Time
	bulk             bool
	inflated         int
}

const udpStart = 64
const udpMax = 4096

// ICMP paths are lossy, rate limited and have a much larger RTT spread than
// UDP. Use a wide window, a safe MTU and a pacer that keeps its floor.
const (
	icmpStart = 256
	icmpFloor = 96
	icmpMax   = 4096
	icmpMTU   = 1280
)

// icmpPacer grows the KCP send window while the path keeps up and only backs
// off after sustained RTT inflation. Unlike pacedKCP it never resets to the
// start window after an idle period, so a speed test cannot collapse the
// window for the connections that follow.
type icmpPacer struct {
	*kcp.UDPSession
	mu    sync.Mutex
	win   int
	base  int
	bytes int
	slow  int
	last  time.Time
}

func (p *icmpPacer) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.win == 0 {
		p.win = icmpStart
		p.last = time.Now()
		p.SetWindowSize(p.win, icmpMax)
	}
	n, e := p.UDPSession.Write(b)
	p.bytes += n
	now := time.Now()
	rtt := int(p.GetSRTT())
	if e != nil || rtt <= 0 || now.Sub(p.last) < max(10*time.Millisecond, time.Duration(rtt)*time.Millisecond) {
		return n, e
	}
	if p.base == 0 || rtt < p.base {
		p.base = rtt
	}
	next := p.win
	if rtt > p.base*3/2 {
		p.slow++
		if p.slow >= 6 {
			next = max(icmpFloor, p.win*7/8)
			p.slow = 0
			p.base = rtt
		}
	} else if p.bytes >= p.win*400 {
		p.slow = 0
		next = min(icmpMax, p.win+max(8, p.win/2))
	}
	if next != p.win {
		p.SetWindowSize(next, icmpMax)
		p.win = next
	}
	p.bytes = 0
	p.last = now
	return n, e
}

func (p *pacedKCP) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	start := time.Now()
	if p.last.IsZero() {
		p.last = start
		p.win = udpStart
	}
	// Batch bulk segments within KCP's flush interval. Interactive writes
	// go out immediately, including when a bulk transfer changes phases.
	bulk := len(b) >= 16<<10 && p.win >= udpStart
	if bulk != p.bulk {
		p.SetWriteDelay(bulk)
		p.bulk = bulk
	}
	n, e := p.UDPSession.Write(b)
	p.bytes += n
	now := time.Now()
	if now.Sub(p.last) < 10*time.Millisecond || e != nil {
		return n, e
	}
	rtt := int(p.GetSRTT())
	if rtt <= 0 || now.Sub(p.last) < time.Duration(rtt)*time.Millisecond {
		return n, e
	}
	if p.base == 0 || rtt < p.base {
		p.base = rtt
	}
	if rtt > p.base && p.win <= 20 {
		p.base++
	}
	next := p.win
	if rtt > p.base+max(8, p.base/4) {
		p.inflated++
	} else {
		p.inflated = 0
	}
	switch {
	case now.Sub(p.last) > max(time.Second, 4*time.Duration(rtt)*time.Millisecond) && p.bytes < 65536:
		next = udpStart
		p.base = rtt
		p.inflated = 0
	case p.inflated >= 2 || now.Sub(start) > time.Duration(2*rtt+10)*time.Millisecond:
		next = max(16, p.win*3/4)
	case p.inflated == 0 && p.bytes >= p.win*650:
		next = min(udpMax, p.win+max(4, p.win/3))
	}
	if next != p.win {
		p.SetWindowSize(next, udpMax)
		p.win = next
	}
	p.bytes = 0
	p.last = now
	return n, e
}
