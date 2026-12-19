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
}

const udpStart = 64
const udpMax = 4096

func (p *pacedKCP) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	start := time.Now()
	if p.last.IsZero() {
		p.last = start
		p.win = udpStart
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
	switch {
	case now.Sub(p.last) > max(time.Second, 4*time.Duration(rtt)*time.Millisecond) && p.bytes < 65536:
		next = udpStart
		p.base = rtt
	case rtt > p.base+max(8, p.base/4) || now.Sub(start) > time.Duration(2*rtt+10)*time.Millisecond:
		next = max(16, p.win*3/4)
	case p.bytes >= p.win*650:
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
