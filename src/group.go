package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

func groupOptions(rows []sample) []sample {
	var ok []sample
	ports := map[[2]int]bool{}
	native := false
	for _, x := range rows {
		if x.Mode == "ssh32" || x.Mode == "ssh22" {
			continue
		}
		key := [2]int{x.Edge, 0}
		if x.Reverse {
			key[1] = 1
		}
		if nativeLink(x.Mode) && native || x.Edge > 0 && ports[key] {
			continue
		}
		native = native || nativeLink(x.Mode)
		ports[key] = true
		ok = append(ok, x)
		if len(ok) == 3 {
			break
		}
	}
	return ok
}
func (p pair) slot(i int) pair {
	if !p.Split {
		p.Base += 4 * i
	}
	if p.Split && p.Compact {
		p.lane = i
	}
	return p
}

// compactGroupOK rejects member sets whose UDP ports would overlap in a
// five-port block (UDP-hop uses Base+2..Base+4).
func compactGroupOK(rows []sample) bool {
	hop, kcp := false, 0
	for _, x := range rows {
		if x.Mode == "udp-hop" {
			hop = true
		}
		if isKCP(x.Mode) {
			kcp++
		}
	}
	return !hop || kcp == 1
}
func (p pair) launchGroup(ctx context.Context, s selection, root, host string) (*live, error) {
	if s.Mode != "balance" || len(s.Ports) == 0 || len(s.Group) < 2 || len(s.Group) > 3 || p.Iran == "" || !p.Compact && p.Base > 65523 {
		return nil, errors.New("bad group")
	}
	if _, e := portList(s.Ports); e != nil {
		return nil, e
	}
	for _, port := range s.Ports {
		if p.reserved(port) {
			return nil, errors.New("reserved port")
		}
	}
	// Validate the group before starting anything. Transient failure in one
	// member must never tear down the other members or block their recovery.
	for _, r := range s.Group {
		if len(r.Group) > 0 || !validMode(r.Mode) {
			return nil, errors.New("invalid member")
		}
	}
	ctx, stop := context.WithCancel(ctx)
	result := &live{stop, make(chan error, 1)}
	var wg sync.WaitGroup
	first := make(chan error, len(s.Group))
	for i, r := range s.Group {
		r.Ports = s.Ports
		r.Peer = s.Peer
		wg.Add(1)
		go func(i int, r selection) {
			defer wg.Done()
			superviseGroupMember(ctx, i, first, func() (*live, error) {
				return p.slot(i).launch(ctx, r, root, host)
			}, 4*time.Second)
		}(i, r)
	}
	go func() { wg.Wait(); result.done <- nil }()
	// The first ready member is enough to acknowledge activation. Even if
	// every initial attempt fails, supervisors continue to recover independently.
	for range s.Group {
		select {
		case <-ctx.Done():
			return result, nil
		case e := <-first:
			if e == nil {
				return result, nil
			}
		}
	}
	return result, nil
}

// Each member owns its lifetime; a failed launch or an unexpected exit
// affects only that member. The first result is buffered by launchGroup.
func superviseGroupMember(ctx context.Context, index int, first chan<- error, start func() (*live, error), delay time.Duration) {
	for ctx.Err() == nil {
		l, e := start()
		if first != nil {
			first <- e
			first = nil
		}
		if e == nil && l != nil {
			select {
			case <-ctx.Done():
				l.close()
				return
			case e = <-l.done:
				l.stop()
			}
		}
		if e != nil {
			log.Printf("group route %d: %v; retrying independently", index+1, e)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

// A connection belongs to exactly one path. No application bytes are read before claim.
type attempt45 struct {
	port int
	net.Conn
	state   atomic.Int32
	signal  chan bool
	stop    chan struct{}
	until   time.Time
	backend atomic.Bool
}

func (a *attempt45) Close() error {
	if a.state.CompareAndSwap(0, 2) {
		a.signal <- false
		return nil
	}
	if a.state.Load() == 1 {
		return a.Conn.Close()
	}
	return nil
}
func claim(c net.Conn) bool {
	a, ok := c.(*attempt45)
	if !ok {
		return true
	}
	if !a.until.IsZero() && time.Now().After(a.until) {
		a.Close()
		return false
	}
	if !a.state.CompareAndSwap(0, 1) {
		return false
	}
	a.signal <- true
	return true
}

type dispatchKey struct{}
type dispatchQueuesKey struct{}

func customerListener(ctx context.Context, port int, addr string) (net.Listener, error) {
	if l, ok := ctx.Value(dispatchKey{}).(*lane); ok {
		queues := l.currentQueues()
		if v, ok := ctx.Value(dispatchQueuesKey{}).(map[int]*edgeQueue); ok {
			queues = v
		}
		q := queues[port]
		if q == nil {
			return nil, errors.New("unknown dispatch port")
		}
		return q, nil
	}
	return net.Listen("tcp4", addr)
}

type groupConfig struct {
	Ports   []int
	Entries []startData
}

func groupEntry(ctx context.Context, root string) error {
	var g groupConfig
	if e := json.Unmarshal([]byte(readText(filepath.Join(root, "routes.json"))), &g); e != nil {
		return e
	}
	if managedIran(root) {
		if v, e := currentPorts(root); e == nil {
			g.Ports = v
			for _, x := range g.Entries {
				for j, arg := range x.Args {
					if arg == "--ports" && j+1 < len(x.Args) {
						x.Args[j+1] = formatPorts(v)
					}
				}
			}
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	for _, x := range g.Entries {
		if len(x.Args) > 0 && x.Args[0] == "portal" && managedIran(root) {
			ctx = withFirewall(ctx, root)
			break
		}
	}
	var ls []net.Listener
	defer func() {
		for _, l := range ls {
			l.Close()
		}
	}()
	for _, port := range g.Ports {
		l, e := net.Listen("tcp4", ":"+strconv.Itoa(port))
		if e != nil {
			return describePortConflict(port, e)
		}
		ls = append(ls, trackPort(l))
	}
	ctx = iranFirewall(ctx, root)
	pub := ls
	sock, e := localControl(filepath.Join(root, "speed.sock"))
	if e != nil {
		return e
	}
	ls = append(ls, sock)
	ports := append(append([]int(nil), g.Ports...), 0)
	lanes := make([]*lane, len(g.Entries))
	errc := make(chan error, len(ls)+len(lanes))
	for i, x := range g.Entries {
		l := &lane{queues: map[int]*edgeQueue{}, label: laneName(i, x)}
		lanes[i] = l
		for _, p := range ports {
			l.queues[p] = newQueue()
		}
		go l.monitor(ctx, i)
		go pulse(ctx, l.report)
		go func(i int, x startData, l *lane) {
			queues := l.queues
			for ctx.Err() == nil {
				child, stop := context.WithCancel(context.WithValue(context.WithValue(ctx, dispatchKey{}, l), dispatchQueuesKey{}, queues))
				e := runLocalGroupMember(child, x)
				stop()
				for _, q := range queues {
					q.Close()
				}
				if ctx.Err() != nil {
					return
				}
				l.bad()
				l.bad()
				log.Printf("route %d: %v; retrying independently", i+1, e)
				select {
				case <-ctx.Done():
					return
				case <-time.After(4 * time.Second):
				}
				nextQueues := make(map[int]*edgeQueue, len(ports))
				for _, p := range ports {
					nextQueues[p] = newQueue()
				}
				l.current.Store(&nextQueues)
				queues = nextQueues
			}
		}(i, x, l)
	}
	slots := make(chan struct{}, 1024)
	var dropped atomic.Uint64
	go pulse(ctx, func() { log.Printf("Health balancer pending=%d rejected=%d", len(slots), dropped.Load()) })
	start := func(l net.Listener, port int) {
		go func() {
			for {
				c, e := l.Accept()
				if e != nil {
					if !errors.Is(e, net.ErrClosed) {
						errc <- e
					}
					return
				}
				select {
				case slots <- struct{}{}:
					go func() {
						defer func() { <-slots }()
						if !routeOne(ctx, c, port, lanes) {
							c.Close()
						}
					}()
				default:
					dropped.Add(1)
					c.Close()
				}
			}
		}()
	}
	for i, l := range ls {
		start(l, ports[i])
	}
	defer watchPorts(ctx, root, pub, start)()
	select {
	case <-ctx.Done():
		return nil
	case e := <-errc:
		return e
	}
}
func runLocalGroupMember(ctx context.Context, x startData) error {
	if len(x.Args) == 0 {
		return errors.New("missing member arguments")
	}
	if nativeLink(x.Mode) {
		cleanup, e := greStart(x.Pin, x.IP, true, x.Mode)
		if e != nil {
			return e
		}
		defer cleanup()
	}
	if x.Args[0] == "portal" {
		return portal(ctx, x.Args[1:])
	}
	return dialDirect(ctx, x.Args[1:])
}

func installGroup(p pair, rows []sample, ports []int, created ...*string) error {
	return installGroupProgress(p, rows, ports, func(string) {}, created...)
}
func installGroupProgress(p pair, rows []sample, ports []int, progress func(string), created ...*string) error {
	if p.Compact && !compactGroupOK(rows) {
		return errors.New("UDP-hop cannot share a 5-port balancer with another UDP route")
	}
	r, e := newRecord("bridge", p.addr("tcp"))
	if e != nil {
		return e
	}
	r.Entry = true
	r.Reverse = true
	r.Wire = "balance"
	r.Transport = "Balancer"
	r.Kind = "Iran " + formatPorts(ports)
	root := filepath.Join(stateRoot, r.Name)
	if e = os.Mkdir(root, 0700); e != nil {
		return e
	}
	keep := false
	defer func() {
		if !keep {
			removeCreatedFiles(r.Name)
		}
	}()
	cfg := groupConfig{Ports: ports}
	group := selection{Mode: "balance", Ports: ports}
	for i, x := range rows {
		v := p.slot(i)
		k := filepath.Join(root, fmt.Sprintf("k%d", i))
		if e = initKeys([]string{"--dir", k, "--sni", x.Name}); e != nil {
			return e
		}
		s := selection{Mode: x.Mode, Reverse: x.Reverse, SNI: x.Name, Edge: x.Edge, Session: readText(filepath.Join(k, "token")), Pin: readText(filepath.Join(k, "pin.txt"))}
		if nativeLink(x.Mode) {
			v.GRE, _, _, _ = greEnds(p.Pin)
		}
		args := []string{"--dir", k, "--ports", formatPorts(ports), "--transport", x.Mode, "--control", "internal"}
		if x.Reverse {
			args = append([]string{"portal", "--link", reverseEndpoint(v, x.Mode, x.Edge)}, args...)
			if cloudMode(x.Mode) {
				args = append(args, "--cf-origin", x.Name)
			}
			if !cloudMode(x.Mode) && p.Split {
				args = append(args, "--fw-peer", p.IP, "--fw-pin", p.Pin)
			}
			if x.Mode == "reality" {
				args = append(args, "--reality-sni", x.Name)
			}
		} else {
			if e = os.WriteFile(filepath.Join(k, "pin.txt"), []byte(p.Pin), 0600); e != nil {
				return e
			}
			peer := v.addr(x.Mode)
			if x.Edge > 0 {
				peer = net.JoinHostPort(x.Name, strconv.Itoa(x.Edge))
			}
			args = append([]string{"direct-client", "--paired", "--connect", peer, "--sni", x.Name}, args...)
		}
		group.Group = append(group.Group, s)
		cfg.Entries = append(cfg.Entries, startData{p.IP, p.Pin, x.Mode, args})
	}
	if e = persist(filepath.Join(root, "routes.json"), cfg); e != nil {
		return e
	}
	if e = markPublicPorts(root, ports); e != nil {
		return e
	}
	if e = p.saveRoute(root, &group); e != nil {
		return e
	}
	keep = true
	if len(created) > 0 {
		*created[0] = r.Name + ".service"
	}
	progress("1/3  Starting local service")
	if e = installUnit(r, []string{"group-entry", root}); e != nil {
		return e
	}
	progress("2/3  Waiting for Kharej activation")
	if e = p.call(group); e != nil {
		return fmt.Errorf("group activation not confirmed, inspect both sides: %w", e)
	}
	progress("3/3  Checking balancer RTT")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for attempt := 0; attempt < 4; attempt++ {
		if attempt > 0 {
			time.Sleep(300 * time.Millisecond)
		}
		if ctx.Err() != nil {
			e = ctx.Err()
			break
		}
		if _, e = socketMeasureCtx(ctx, filepath.Join(root, "speed.sock"), "balance", 0); e == nil {

			return nil
		}
	}
	return fmt.Errorf("group RTT failed: %w", e)
}
func speedListener(ctx context.Context, s string) (net.Listener, error) {
	if _, ok := ctx.Value(dispatchKey{}).(*lane); ok {
		return customerListener(ctx, 0, "")
	}
	return localControl(s)
}
