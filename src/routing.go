package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

const routeBudget = 8 * time.Second

var adaptive460 = os.Getenv("REVLINK_ADAPTIVE") == "1"

type lane struct {
	delay                   atomic.Int64
	sampled                 atomic.Int64
	queues                  map[int]*edgeQueue
	current                 atomic.Pointer[map[int]*edgeQueue]
	retry                   atomic.Int64
	streak                  atomic.Uint32
	failed, success, probes atomic.Uint64
	rtt                     atomic.Int64
	initGate                sync.Once
	gate                    chan struct{}
	pending                 atomic.Int32
	capacityUntil           atomic.Int64
	// The socket on port zero goes only to RevLink's private test handler.
	label string
}

func (l *lane) healthy() {
	l.streak.Store(0)
	if l.retry.Swap(0) != 0 {
		log.Printf("Balancer %s recovered", l.label)
	}
}

// Confirm new failures promptly, then back off repeated failures.
const (
	probeEvery = 5 * time.Second
	probeRetry = 2 * time.Second
	downAfter  = 2
	downHold   = 10 * time.Minute
)

func (l *lane) currentQueues() map[int]*edgeQueue {
	if v := l.current.Load(); v != nil {
		return *v
	}
	return l.queues
}
func (l *lane) probing() bool { return l.currentQueues()[0] != nil }
func (l *lane) bad() {
	n := l.streak.Add(1)
	now := time.Now()
	old := l.retry.Load()
	if l.probing() && n >= downAfter {
		if old < now.Add(time.Minute).UnixNano() && l.retry.CompareAndSwap(old, now.Add(downHold).UnixNano()) {
			log.Printf("Balancer %s down, new connections use the next route until it recovers", l.label)
		}
		return
	}
	if n < 3 {
		return
	}
	if old <= now.UnixNano() && l.retry.CompareAndSwap(old, now.Add(5*time.Second).UnixNano()) {
		log.Printf("Balancer %s cooling for 5s after consecutive failures", l.label)
	}
}
func (l *lane) state() string {
	left := l.retry.Load() - time.Now().UnixNano()
	if left > int64(time.Minute) {
		return "down"
	}
	if left > 0 {
		return "cooling"
	}
	if l.streak.Load() != 0 {
		return "degraded"
	}
	if l.success.Load() == 0 && l.rtt.Load() == 0 {
		return "starting"
	}
	return "ready"
}
func attemptDeadline(c net.Conn) time.Time {
	if a, ok := c.(*attempt45); ok && !a.until.IsZero() {
		return a.until
	}
	return time.Now().Add(routeBudget)
}
func attemptStop(c net.Conn) <-chan struct{} {
	if a, ok := c.(*attempt45); ok {
		return a.stop
	}
	return nil
}
func obsolete(c net.Conn) bool {
	a, ok := c.(*attempt45)
	return ok && a.state.Load() == 2
}
func (l *lane) dispatch(ctx context.Context, c net.Conn, port int, until time.Time) (ok, targetErr bool) {
	queues := l.currentQueues()
	q := queues[port]
	override := 0
	if q == nil && port > 0 {
		for n, x := range queues {
			if n > 0 {
				q = x
				override = port
				break
			}
		}
	}
	if q == nil || time.Until(until) <= 0 {
		return false, false
	}
	select {
	case <-q.done:
		return false, false
	default:
	}
	a := &attempt45{port: override, Conn: c, signal: make(chan bool, 1), stop: make(chan struct{}), until: until}
	defer close(a.stop)
	select {
	case q.in <- a:
	default:
		timer := time.NewTimer(min(time.Until(until), 250*time.Millisecond))
		select {
		case q.in <- a:
			timer.Stop()
		case <-q.done:
			timer.Stop()
			return false, false
		case <-ctx.Done():
			timer.Stop()
			return false, false
		case <-timer.C:
			return false, false
		}
	}
	select {
	case ok := <-a.signal:
		return ok, a.backend.Load()
	default:
	}
	timeout := time.NewTimer(time.Until(until))
	defer timeout.Stop()
	select {
	case ok := <-a.signal:
		return ok, a.backend.Load()
	case <-ctx.Done():
	case <-q.done:
	case <-timeout.C:
	}
	// Only the winner may read client data. An abandoned handler must release its upstream.
	a.state.CompareAndSwap(0, 2)
	return a.state.Load() == 1, a.backend.Load()
}
func targetRefused(c net.Conn) {
	if a, ok := c.(*attempt45); ok {
		a.backend.Store(true)
	}
}

// Prefer another healthy lane briefly on local saturation, without demoting the route.
func saturated(c net.Conn, ctx context.Context) {
	targetRefused(c)
	if l, ok := ctx.Value(dispatchKey{}).(*lane); ok {
		l.capacityUntil.Store(time.Now().Add(250 * time.Millisecond).UnixNano())
	}
}
func orderLoaded(active []*lane, now int64) int {
	// Sample each lane once. A second load can change class mid-sort.
	normal := 0
	for i, l := range active {
		if l.capacityUntil.Load() > now || l.pending.Load() >= 64 {
			continue
		}
		if normal != i {
			copy(active[normal+1:i+1], active[normal:i])
			active[normal] = l
		}
		normal++
	}
	return normal
}
func routeOne(ctx context.Context, c net.Conn, port int, lanes []*lane) bool {
	end := time.Now().Add(routeBudget)
	// Keep configured priority within each class. Even when all are cooling,
	// try each once, with bounded parallelism and a shared absolute deadline.
	if len(lanes) > 3 {
		return false
	}
	var order [3]*lane
	n, normal := 0, 0
	now := time.Now().UnixNano()
	for _, l := range lanes {
		if l.retry.Load() <= now {
			order[n] = l
			n++
		} else {
			order[len(lanes)-1-normal] = l
			normal++
		}
	}
	for i, j := n, len(lanes)-1; i < j; i, j = i+1, j-1 {
		order[i], order[j] = order[j], order[i]
	}
	eligible := orderLoaded(order[:n], now)
	if adaptive460 && eligible > 1 {
		prefer460(order[:eligible], now)
	}
nextLane:
	for i, l := range order[:len(lanes)] {
		if ctx.Err() != nil || time.Until(end) <= 0 {
			return false
		}
		if i >= n {
			l.initGate.Do(func() { l.gate = make(chan struct{}, 4) })
			select {
			case l.gate <- struct{}{}:
			default:
				timer := time.NewTimer(min(300*time.Millisecond, time.Until(end)))
				select {
				case l.gate <- struct{}{}:
					timer.Stop()
				case <-ctx.Done():
					timer.Stop()
					return false
				case <-timer.C:
					continue nextLane
				}
			}
		}
		left := len(lanes) - i
		until := time.Now().Add(time.Until(end) / time.Duration(left))
		if l.pending.Add(1) > 128 && i+1 < n {
			l.pending.Add(-1)
			continue
		}
		ok, backend := l.dispatch(ctx, c, port, until)
		l.pending.Add(-1)
		if i >= n {
			<-l.gate
		}
		if ok {
			l.success.Add(1)
			l.healthy()
			return true
		}
		if ctx.Err() != nil {
			return false
		}
		l.failed.Add(1)
		if !backend {
			l.bad()
		}
	}
	return false
}
func (l *lane) probe(ctx context.Context) bool {
	a, b := net.Pipe()
	defer b.Close()
	defer a.Close()
	end := time.Now().Add(4 * time.Second)
	b.SetDeadline(end)
	ok, _ := l.dispatch(ctx, a, 0, end)
	if !ok {
		return false
	}
	if putByte(b, 33) != nil {
		return false
	}
	v, e := exchange(b, sample{}, 0)
	if e != nil {
		return false
	}
	l.rtt.Store(max(1, int64(v.RTT*1000)))
	if adaptive460 {
		l.record460(l.rtt.Load(), time.Now().UnixNano())
	}
	return true
}
func (l *lane) monitor(ctx context.Context, index int) {
	poll := time.NewTicker(time.Second)
	defer poll.Stop()
	next := time.Now().Add(time.Duration(2+index) * time.Second)
	var served uint64
	var lastProbe time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-poll.C:
			if !l.probing() {
				continue
			}
			if l.streak.Load() == 1 && next.After(now.Add(probeRetry)) {
				next = now.Add(time.Second)
			}
			if now.Before(next) {
				continue
			}
			recent := l.success.Load()
			if recent != served && l.streak.Load() == 0 && l.retry.Load() == 0 && time.Since(lastProbe) < 30*time.Second {
				served = recent
				next = now.Add(probeEvery)
				continue
			}
			served = recent
			lastProbe = now
			l.probes.Add(1)
			ok := l.probe(ctx)
			if ok {
				l.healthy()
				delay := probeEvery
				if (index > 0 || l.capacityUntil.Load() > now.UnixNano()) && l.pending.Load() == 0 {
					delay *= 2
				}
				next = time.Now().Add(delay)
			} else {
				l.bad()
				next = time.Now().Add(recoveryDelay(l.streak.Load()))
			}
		}
	}
}
func recoveryDelay(n uint32) time.Duration {
	if n <= 2 {
		return probeRetry
	}
	return probeRetry << min(n-2, 3)
}
func (l *lane) report() {
	log.Printf("Health %s state=%s pending=%d served=%d failed=%d probes=%d last_rtt_ms=%.2f", l.label, l.state(), l.pending.Load(), l.success.Load(), l.failed.Load(), l.probes.Load(), float64(l.rtt.Load())/1000)
}
func laneName(i int, x startData) string {
	return fmt.Sprintf("route=%d/%s/%s", i+1, direction(x.Args[0] == "portal"), label(x.Mode))
}
