package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"flag"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const directOpen byte = 81
const directWarm byte = 82
const warmReady byte = 83

func serveDirect(ctx context.Context, args []string) error {
	return servePrepared(ctx, args, nil)
}
func servePrepared(ctx context.Context, args []string, ready chan<- struct{}) error {
	fs := flag.NewFlagSet("direct-server", flag.ContinueOnError)
	host := fs.String("target-host", "127.0.0.1", "local service IP")
	probeOnly := fs.Bool("probe-only", false, "only accept benchmarks")
	address := fs.String("link", ":24449", "five-digit TLS listener on Kharej (ICMP uses host only)")
	rawPorts := fs.String("ports", "", "allowed loopback TCP destinations")
	dir := fs.String("dir", "revlink-keys", "key directory")
	max := fs.Int("max", 512, "maximum simultaneous streams")
	realName := fs.String("reality-sni", "", "required for REALITY listener")
	transport := transportFlag(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	_, rawPort, err := net.SplitHostPort(*address)
	port, portErr := strconv.Atoi(rawPort)
	if isICMP(*transport) {
		// Raw ICMP has no transport port; the address selects the IPv4 bind host.
		if err != nil {
			return errors.New("ICMP link address must be IPv4 host:port")
		}
	} else if err != nil || portErr != nil || (!validLinkPort(port) && !cloudMode(*transport) && !(*transport == "ssh22" && port == 22)) {
		return errors.New("direct link port must be 10000..65535")
	}
	ports, err := parsePorts(*rawPorts)
	if err != nil {
		return err
	}
	allowed, err := portList(ports)
	if err != nil {
		return err
	}
	if !isICMP(*transport) && allowed[uint16(port)] && !cloudMode(*transport) {
		return errors.New("link port conflicts with a customer port")
	}
	if *max < 1 || *max > 1024 {
		return errors.New("max must be 1..1024")
	}
	token, err := loadToken(filepath.Join(*dir, "token"))
	if err != nil {
		return err
	}
	if secret, ok := ctx.Value(activeKey{}).([]byte); ok {
		token = secret
	}
	cert, err := tls.LoadX509KeyPair(filepath.Join(*dir, "cert.pem"), filepath.Join(*dir, "key.pem"))
	if err != nil {
		return err
	}
	l, err := listenTransport(ctx, *transport, *address, &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}, *realName, token, true)
	if err != nil {
		return err
	}
	defer l.Close()
	defer closeOnCancel(ctx, l)()
	if ready != nil {
		close(ready)
	}
	log.Printf("Direct server ready: link %s | allowed destinations %s", l.Addr(), formatPorts(ports))
	slots := make(chan struct{}, *max)
	var failures atomic.Uint64
	go periodic(ctx, func() { log.Printf("Direct server active=%d rejected=%d", len(slots), failures.Load()) })
	for {
		c, e := l.Accept()
		if e != nil {
			if ctx.Err() != nil {
				return nil
			}
			return e
		}
		select {
		case slots <- struct{}{}:
		default:
			failures.Add(1)
			c.Close()
			continue
		}
		go func() {
			defer func() { c.Close(); <-slots }()
			defer closeOnCancel(ctx, c)()
			_ = c.SetDeadline(time.Now().Add(8 * time.Second))
			var header [tokenLength + 1]byte
			if _, e := io.ReadFull(c, header[:]); e != nil {
				return
			}
			if subtle.ConstantTimeCompare(header[:tokenLength], linkProof(c, *transport, token)) != 1 {
				return
			}

			switch header[tokenLength] {
			case 84:
				serveSample(c, *transport)
				return
			case directWarm:
				if putByte(c, warmReady) != nil {
					return
				}
				_ = c.SetDeadline(time.Now().Add(25 * time.Second))
			case directOpen:
			default:
				return
			}
			var wirePort [2]byte
			if _, e := io.ReadFull(c, wirePort[:]); e != nil {
				return
			}
			_ = c.SetDeadline(time.Now().Add(5 * time.Second))
			targetPort := binary.BigEndian.Uint16(wirePort[:])
			if targetPort == 0 {
				speedTarget(c, *transport)
				return
			}
			if *probeOnly || !portAllowed(ctx, allowed, targetPort) {
				_ = putByte(c, targetFailed)
				return
			}
			dialer := net.Dialer{Timeout: 3 * time.Second}
			dest, e := dialer.DialContext(ctx, "tcp", net.JoinHostPort(*host, strconv.Itoa(int(targetPort))))
			if e != nil {
				_ = putByte(c, targetFailed)
				log.Printf("Direct target %d unavailable", targetPort)
				return
			}
			defer dest.Close()
			if putByte(c, targetOK) != nil {
				return
			}
			_ = c.SetDeadline(time.Time{})
			relay(ctx, c, dest, 2*time.Minute, nil, nil)
		}()
	}
}

func dialDirect(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("direct-client", flag.ContinueOnError)
	pinned := fs.Bool("paired", false, "certificate pin determines peer identity")
	peer := fs.String("connect", "", "Kharej TLS host:port")
	bind := fs.String("bind", "0.0.0.0", "IPv4 address for customer listeners")
	rawPorts := fs.String("ports", "", "customer destination TCP ports")
	control := fs.String("control", "", "private speed socket")
	mappingArg := fs.String("listen-map", "", "optional local:remote mappings")
	warm := fs.Int("warm", 32, "number of pre-authenticated connections (0 disables)")
	sni := fs.String("sni", "", "optional TLS server name")
	dir := fs.String("dir", "revlink-keys", "directory with token and pin.txt")
	max := fs.Int("max", 512, "maximum simultaneous streams")
	transport := transportFlag(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if _, _, err := net.SplitHostPort(*peer); err != nil {
		return err
	}
	if net.ParseIP(*bind).To4() == nil {
		return errors.New("bind must be an IPv4 address")
	}
	if *max < 1 || *max > 1024 {
		return errors.New("max must be 1..1024")
	}
	root := filepath.Dir(*dir)
	editable := managedIran(root) && ctx.Value(dispatchKey{}) == nil && *bind == "0.0.0.0" && *mappingArg == ""
	if editable {
		if v, e := currentPorts(root); e == nil {
			*rawPorts = formatPorts(v)
		}
	}
	ports, err := parsePorts(*rawPorts)
	if err != nil {
		return err
	}
	allowed, err := portList(ports)
	if err != nil {
		return err
	}
	if *warm < 0 || *warm > 32 {
		return errors.New("warm must be between 0 and 32")
	}
	mappings, err := parseMappings(*mappingArg)
	if err != nil {
		return err
	}
	if len(mappings) == 0 {
		for _, port := range ports {
			mappings = append(mappings, portMapping{port, port})
		}
	}
	for _, pair := range mappings {
		if !allowed[uint16(pair.target)] {
			return errors.New("listen-map contains a target missing from --ports")
		}
	}
	token, err := loadToken(filepath.Join(*dir, "token"))
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(filepath.Join(*dir, "pin.txt"))
	if err != nil {
		return err
	}
	pin, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(pin) != sha256.Size {
		return errors.New("invalid certificate pin")
	}
	name, err := normalizeSNI(*sni)
	if err != nil {
		return err
	}
	base := tls.Dialer{NetDialer: &net.Dialer{Timeout: handshakeLimit}, Config: &tls.Config{
		MinVersion: tls.VersionTLS13, ServerName: name, InsecureSkipVerify: true,
		ClientSessionCache: tls.NewLRUClientSessionCache(64),
		VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 {
				return errors.New("no remote certificate")
			}
			leaf := state.PeerCertificates[0]
			fingerprint := sha256.Sum256(leaf.Raw)
			now := time.Now()
			if subtle.ConstantTimeCompare(pin, fingerprint[:]) != 1 || now.Before(leaf.NotBefore) || now.After(leaf.NotAfter) {
				return errors.New("remote certificate pin or validity check failed")
			}
			if name != "" && !*pinned {
				return leaf.VerifyHostname(name)
			}
			return nil
		},
	}}
	dialer, err := newLinkDialer(ctx, *transport, *peer, base, token)
	if err != nil {
		return err
	}
	var pool atomic.Pointer[linkDialer]
	pool.Store(dialer)
	ready := make(chan idleConn, *warm)
	if _, ok := ctx.Value(dispatchKey{}).(*lane); ok && *pinned && dynamicName(*transport) {
		go serveMemberName(ctx, *dir, *transport, func(n string) (func(), error) {
			next := base
			next.Config = base.Config.Clone()
			next.Config.ServerName = n
			next.Config.ClientSessionCache = tls.NewLRUClientSessionCache(64)
			nd, e := newLinkDialer(ctx, *transport, *peer, next, token)
			if e != nil {
				return nil, e
			}
			return func() {
				prev := pool.Swap(nd)
				for _, tr := range prev.h2 {
					if x, ok := tr.(interface{ CloseIdleConnections() }); ok {
						x.CloseIdleConnections()
					}
				}
				for {
					select {
					case item := <-ready:
						item.conn.Close()
					default:
						return
					}
				}
			}, nil
		})
	}
	refill := make(chan struct{}, 1)
	if *warm > 0 {
		go sweepIdle(ctx, ready)
		go fillDirectWarm(ctx, &pool, *peer, token, ready, refill)
	}
	listeners := make([]net.Listener, 0, len(mappings))
	defer func() {
		for _, l := range listeners {
			l.Close()
		}
	}()
	for _, pair := range mappings {
		port := pair.input
		address := net.JoinHostPort(*bind, strconv.Itoa(port))
		l, e := customerListener(ctx, port, address)
		if e != nil {
			return describePortConflict(port, e)
		}
		if editable {
			l = trackPort(l)
		}
		listeners = append(listeners, l)
		defer closeOnCancel(ctx, l)()
	}
	pub := listeners
	if !editable && ctx.Value(dispatchKey{}) == nil && *bind == "0.0.0.0" {
		root := filepath.Dir(*dir)
		ctxFW := iranFirewall(ctx, root)
		defer permitCustomers(ctxFW, root, listeners)()
	}
	customerList := formatMappings(mappings)
	if *control != "" {
		l, e := speedListener(ctx, *control)
		if e != nil {
			return e
		}
		defer closeOnCancel(ctx, l)()
		listeners = append(listeners, l)
		mappings = append(mappings, portMapping{})
	}
	slots := make(chan struct{}, *max)
	errs := make(chan error, len(listeners))
	var served, failed, rejected, warmHits, cold atomic.Uint64
	var toCustomer, toRemote atomic.Uint64
	log.Printf("Direct client ready: customer mappings %s | remote link %s | warm=%d", customerList, *peer, *warm)
	go pulse(ctx, func() {
		log.Printf("Direct client active=%d ready=%d warm_hits=%d cold=%d served=%d failed=%d rejected=%d",
			len(slots), len(ready), warmHits.Load(), cold.Load(), served.Load(), failed.Load(), rejected.Load())
	})
	start := func(l net.Listener, target int) {
		go func() {
			for {
				customer, e := l.Accept()
				if e != nil {
					if !errors.Is(e, net.ErrClosed) {
						errs <- e
					}
					return
				}
				select {
				case slots <- struct{}{}:
				default:
					rejected.Add(1)
					saturated(customer, ctx)
					customer.Close()
					continue
				}
				go func() {
					defer func() { customer.Close(); <-slots }()
					defer closeOnCancel(ctx, customer)()
					port := target
					if a, ok := customer.(*attempt45); ok && a.port > 0 {
						port = a.port
					}
					if obsolete(customer) {
						return
					}
					end := attemptDeadline(customer)
					var remote net.Conn
					select {
					case item := <-ready:
						select {
						case refill <- struct{}{}:
						default:
						}
						if time.Now().Before(item.expires) {
							warmEnd := time.Now().Add(time.Until(end) / 2)
							status, err := openUntil(item.conn, port, nil, warmEnd)
							if err == nil && status == targetOK {
								remote = item.conn
								warmHits.Add(1)
							} else {
								item.conn.Close()
								if err == nil && status == targetFailed {
									targetRefused(customer)
									failed.Add(1)
									return
								}
							}
						} else {
							item.conn.Close()
						}
					default:
					}
					if remote == nil {
						cold.Add(1)
						if obsolete(customer) || time.Now().After(end) {
							return
						}
						dialCtx, stopDial := context.WithCancel(ctx)
						defer stopDial()
						timeout := time.AfterFunc(time.Until(end), stopDial)
						conn, err := pool.Load().DialContext(dialCtx, "tcp", *peer)
						timeout.Stop()
						if err != nil {
							failed.Add(1)
							return
						}
						if obsolete(customer) {
							conn.Close()
							return
						}
						status, err := openUntil(conn, port, linkProof(conn, *transport, token), end)
						if err == nil && status == targetFailed {
							targetRefused(customer)
						}
						if err != nil || status != targetOK {
							conn.Close()
							failed.Add(1)
							return
						}
						remote = conn
					}
					defer remote.Close()
					defer closeOnCancel(ctx, remote)()
					if !claim(customer) {
						return
					}
					served.Add(1)
					relay(ctx, customer, remote, 2*time.Minute, &toCustomer, &toRemote)
				}()
			}
		}()
	}
	for i, l := range listeners {
		start(l, mappings[i].target)
	}
	if editable {
		defer watchPorts(iranFirewall(ctx, root), root, pub, start)()
	}
	select {
	case <-ctx.Done():
		return nil
	case e := <-errs:
		if ctx.Err() != nil {
			return nil
		}
		return e
	}
}

func openDirectTarget(conn net.Conn, port int, token []byte) (byte, error) {
	return openUntil(conn, port, token, time.Now().Add(5*time.Second))
}
func openUntil(conn net.Conn, port int, token []byte, end time.Time) (byte, error) {
	_ = conn.SetDeadline(time.Now().Add(min(time.Until(end), 5*time.Second)))
	var frame [tokenLength + 3]byte
	n := 0
	if len(token) > 0 {
		copy(frame[:], token)
		frame[tokenLength] = directOpen
		n = tokenLength + 1
	}
	binary.BigEndian.PutUint16(frame[n:n+2], uint16(port))
	if _, err := conn.Write(frame[:n+2]); err != nil {
		return 0, err
	}
	status, err := readByte(conn)
	if err == nil && status == targetOK {
		_ = conn.SetDeadline(time.Time{})
	}
	return status, err
}

func fillDirectWarm(ctx context.Context, pool *atomic.Pointer[linkDialer], peer string, token []byte, ready chan idleConn, refill <-chan struct{}) {
	failures := uint32(0)
	lastDemand := time.Now()
	for ctx.Err() == nil {
		pause := 5 * time.Second
		wake := refill
		goal := cap(ready)
		if constrained.Load() || time.Since(lastDemand) > 30*time.Second {
			goal = min(goal, 1)
		}
		if len(ready) < goal {
			dialer := pool.Load()
			conn, err := dialer.DialContext(ctx, "tcp", peer)
			if err == nil {
				_ = conn.SetDeadline(time.Now().Add(handshakeLimit))
				frame := make([]byte, tokenLength+1)
				copy(frame, linkProof(conn, dialer.mode, token))
				frame[tokenLength] = directWarm
				if _, err = conn.Write(frame); err == nil {
					var status byte
					status, err = readByte(conn)
					if err == nil && status != warmReady {
						err = errors.New("warm connection refused")
					}
				}
				if err == nil {
					if pool.Load() != dialer {
						conn.Close()
						continue
					}
					expiry := time.Now().Add(17 * time.Second)
					_ = conn.SetDeadline(expiry)
					select {
					case ready <- idleConn{conn, expiry}:
						failures = 0
					case <-ctx.Done():
						conn.Close()
						return
					}
					continue
				}
				conn.Close()
			}
			failures++
			pause = time.Second << min(failures-1, 3)
			wake = nil
		}
		timer := time.NewTimer(pause)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-wake:
			lastDemand = time.Now()
			timer.Stop()
		case <-timer.C:
		}
	}
}
