package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const (
	idleLifetime   = 45 * time.Second
	handshakeLimit = 5 * time.Second
	tokenLength    = 32
)
const (
	authOK          byte = 1
	openStream      byte = 2
	targetOK        byte = 3
	targetFailed    byte = 4
	targetBusy      byte = 5
	authMultiOK     byte = 6
	openMultiStream byte = 7
)

func failCommand(v any) {
	fmt.Fprintln(os.Stderr, "Error:", v)
	os.Exit(1)
}

func main() {
	if interactiveCommand(os.Args) {
		// Terminal output belongs to the UI. Services run in separate processes.
		log.SetOutput(io.Discard)
	} else {
		resources454()
	}
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	if value := os.Getenv("REVLINK_COPY_KIB"); value != "" {
		kb, err := strconv.Atoi(value)
		if err != nil || (kb != 32 && kb != 64 && kb != 128) {
			failCommand("REVLINK_COPY_KIB must be 32, 64 or 128")
		}
		copyBytes = kb * 1024
	}
	if len(os.Args) < 2 {
		if os.PathSeparator == 92 {
			preview()
			return
		}
		if err := runMenu(); err != nil {
			failCommand(err)
		}
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var err error
	switch os.Args[1] {
	case "shared-origin":
		err = runShared(ctx, os.Args[2:])
	case "firewall-clean":
		if len(os.Args) != 3 || !unitID.MatchString(os.Args[2]) {
			return
		}
		err = cleanRules(filepath.Join(stateRoot, os.Args[2]))
	case "group-entry":
		if len(os.Args) != 3 {
			return
		}
		err = groupEntry(ctx, os.Args[2])
	case "trial":
		err = trial(ctx, os.Args[2:])
	case "panel-preview":
		err = panelPreview()
	case "preview":
		err = preview()
	case "cf-ports":
		err = cfPorts(ctx, os.Args[2:])
	case "edge-pick":
		err = edgePick(ctx, os.Args[2:])
	case "version":
		fmt.Println("RevLink v4.5.40")
	case "ssh32-target":
		err = sshTarget32(os.Stdout)
	case "ssh32":
		err = sshRun32(ctx, os.Args[2:])
	case "entry":
		err = entry42(ctx, os.Args[2:])
	case "agent":
		err = agent(ctx, os.Args[2:])
	case "menu":
		err = runMenu()
	case "init":
		err = initKeys(os.Args[2:])
	case "portal":
		err = portal(ctx, os.Args[2:])
	case "bridge":
		err = bridge(ctx, os.Args[2:])
	case "direct-server":
		err = serveDirect(ctx, os.Args[2:])
	case "direct-client":
		err = dialDirect(ctx, os.Args[2:])
	case "bench-serve":
		err = benchServe(ctx, os.Args[2:])
	case "bench":
		err = bench(ctx, os.Args[2:])
	case "bench-max":
		err = benchMax(ctx, os.Args[2:])
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		var conflict *portConflict
		if errors.As(err, &conflict) {
			fmt.Fprintln(os.Stderr, "Error:", conflict)
			os.Exit(98)
		}
		failCommand(err)
	}
}

func normalizeSNI(input string) (string, error) {
	name := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(input), ".")))
	if name == "" {
		return "", nil
	}
	if len(name) > 253 || net.ParseIP(name) != nil || !strings.Contains(name, ".") {
		return "", errors.New("SNI must be a DNS hostname, e.g. tunnel.example.com")
	}
	for _, part := range strings.Split(name, ".") {
		if len(part) < 1 || len(part) > 63 || part[0] == '-' || part[len(part)-1] == '-' {
			return "", errors.New("invalid SNI hostname label")
		}
		for _, c := range part {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return "", errors.New("use an ASCII DNS hostname for SNI")
			}
		}
	}
	return name, nil
}

func initKeys(args []string) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	dir := fs.String("dir", "revlink-keys", "new directory for TLS certificate, key and token")
	sni := fs.String("sni", "", "optional DNS name to include in certificate")
	if err := fs.Parse(args); err != nil {
		return err
	}
	name, err := normalizeSNI(*sni)
	if err != nil {
		return err
	}
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return err
	}
	now := time.Now()
	cert := x509.Certificate{SerialNumber: serial, NotBefore: now.Add(-time.Hour),
		NotAfter: now.AddDate(1, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true}
	if name != "" {
		cert.DNSNames = []string{name}
	}
	der, err := x509.CreateCertificate(rand.Reader, &cert, &cert, &private.PublicKey, private)
	if err != nil {
		return err
	}
	pk, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		return err
	}
	secret := make([]byte, tokenLength)
	if _, err = rand.Read(secret); err != nil {
		return err
	}
	if err = os.Mkdir(*dir, 0700); err != nil {
		return err
	}
	files := map[string][]byte{
		"cert.pem": pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		"key.pem":  pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pk}),
		"token":    []byte(base64.RawURLEncoding.EncodeToString(secret) + "\n"),
		"pin.txt":  []byte(fmt.Sprintf("%x\n", sha256.Sum256(der))),
	}
	for path, data := range files {
		if err = os.WriteFile(filepath.Join(*dir, path), data, 0600); err != nil {
			return err
		}
	}
	if len(os.Args) > 1 && os.Args[1] == "init" {
		fmt.Printf("Certificate SHA-256 pin: %x\n", sha256.Sum256(der))
	}

	return nil
}

func loadToken(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	token, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(token) != tokenLength {
		return nil, errors.New("invalid token file")
	}
	return token, nil
}
func readByte(c net.Conn) (byte, error) {
	var b [1]byte
	_, err := io.ReadFull(c, b[:])
	return b[0], err
}
func putByte(c net.Conn, b byte) error {
	_, err := c.Write([]byte{b})
	return err
}
func closeOnCancel(ctx context.Context, c io.Closer) func() bool {
	return context.AfterFunc(ctx, func() { _ = c.Close() })
}

type idleConn struct {
	conn    net.Conn
	expires time.Time
}

func portList(ports []int) (map[uint16]bool, error) {
	if len(ports) == 0 || len(ports) > 64 {
		return nil, errors.New("enter 1 to 64 distinct TCP ports")
	}
	allowed := make(map[uint16]bool, len(ports))
	for _, port := range ports {
		if !validPort(port) || allowed[uint16(port)] {
			return nil, errors.New("ports must be distinct integers from 1 through 65535")
		}
		allowed[uint16(port)] = true
	}
	return allowed, nil
}
func parsePorts(raw string) ([]int, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	ports := make([]int, 0, len(parts))
	for _, part := range parts {
		port, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil {
			return nil, errors.New("use comma-separated TCP ports, e.g. 6001,6002")
		}
		ports = append(ports, port)
	}
	_, err := portList(ports)
	return ports, err
}

type portMapping struct{ input, target int }

func parseMappings(raw string) ([]portMapping, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	if len(parts) > 64 {
		return nil, errors.New("at most 64 customer ports are allowed")
	}
	mappings := make([]portMapping, 0, len(parts))
	seen := make(map[int]bool)
	for _, part := range parts {
		left, right, pair := strings.Cut(strings.TrimSpace(part), ":")
		if !pair {
			right = left
		}
		input, e1 := strconv.Atoi(strings.TrimSpace(left))
		target, e2 := strconv.Atoi(strings.TrimSpace(right))
		if e1 != nil || e2 != nil || !validPort(input) || !validPort(target) {
			return nil, errors.New("use ports 1..65535, as PORT or PORTAL:BRIDGE")
		}
		if seen[input] {
			return nil, fmt.Errorf("duplicate Portal port %d", input)
		}
		seen[input] = true
		mappings = append(mappings, portMapping{input, target})
	}
	return mappings, nil
}

func formatMappings(mappings []portMapping) string {
	items := make([]string, 0, len(mappings))
	for _, pair := range mappings {
		item := strconv.Itoa(pair.input)
		if pair.input != pair.target {
			item += ":" + strconv.Itoa(pair.target)
		}
		items = append(items, item)
	}
	return strings.Join(items, ",")
}

func formatPorts(ports []int) string {
	items := make([]string, len(ports))
	for i, port := range ports {
		items[i] = strconv.Itoa(port)
	}
	return strings.Join(items, ",")
}

func portal(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("portal", flag.ContinueOnError)
	addr := fs.String("link", ":24449", "TLS listener for Bridge")
	control := fs.String("control", "", "private speed socket")
	probeOnly := fs.Bool("probe-only", false, "only local test socket")
	public := fs.String("listen", "127.0.0.1:16000", "legacy single-port customer listener")
	portArg := fs.String("ports", "", "ports or Iran:Kharej mappings, e.g. 6001,16009:6009")
	bind := fs.String("bind", "127.0.0.1", "customer bind address in multi-port mode")
	dir := fs.String("dir", "revlink-keys", "key directory")
	max := fs.Int("max", 512, "maximum simultaneous client streams")
	perIP := fs.Int("per-ip", 0, "optional simultaneous streams per client IP, 0 disables")
	streamIdle := fs.Duration("stream-idle", 2*time.Minute, "close streams with no payload in either direction; 0 disables")
	queue := fs.Int("queue", 64, "maximum ready Bridge sockets")
	fwPeer := fs.String("fw-peer", "", "managed reverse peer")
	fwPin := fs.String("fw-pin", "", "native link identifier")
	cfOrigin := fs.String("cf-origin", "", "Iran proxied hostname")
	realName := fs.String("reality-sni", "", "required for REALITY listener")
	transport := transportFlag(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *perIP < 0 || *perIP > *max || !validIdle(*streamIdle) {
		return errors.New("per-ip must be 0..max and stream-idle must be 0 or at least 1s")
	}
	if *max < 1 || *max > 1024 || *queue < 1 || *queue > 256 {
		return errors.New("max must be 1..1024 and queue must be 1..256")
	}
	editable := managedIran(filepath.Dir(*dir)) && !*probeOnly && ctx.Value(dispatchKey{}) == nil && *bind == "0.0.0.0"
	if editable {
		if v, e := currentPorts(filepath.Dir(*dir)); e == nil {
			*portArg = formatPorts(v)
		}
	}
	mappings, err := parseMappings(*portArg)
	if err != nil {
		return err
	}
	multi := len(mappings) > 0
	if multi {
		ip := net.ParseIP(*bind).To4()
		if ip == nil || ip.IsMulticast() {
			return errors.New("multi-port bind must be an IPv4 address")
		}
		*bind = ip.String()
	}
	cert, err := tls.LoadX509KeyPair(filepath.Join(*dir, "cert.pem"), filepath.Join(*dir, "key.pem"))
	if err != nil {
		return err
	}
	token, err := loadToken(filepath.Join(*dir, "token"))
	if err != nil {
		return err
	}
	owner := ctx
	if cloudMode(*transport) && *cfOrigin != "" {

		next, closeOrigin, e := startReverseOrigin(ctx, *transport, *addr, *cfOrigin, *dir, *probeOnly)
		if e != nil {
			return e
		}
		defer closeOrigin()
		ctx = next
	}
	link, err := listenTransport(ctx, *transport, *addr, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}, *realName, token, false)
	if err != nil {
		return err
	}
	defer link.Close()
	root := filepath.Dir(*dir)
	if !*probeOnly && ctx.Value(dispatchKey{}) == nil {
		ctx = iranFirewall(ctx, root)
	}
	if *fwPeer != "" && !cloudMode(*transport) {
		if !publicIran(*fwPeer) {
			return errors.New("invalid reverse firewall peer")
		}
		_, rawPort, e := net.SplitHostPort(*addr)
		if e != nil {
			return e
		}
		port, e := strconv.Atoi(rawPort)
		if e != nil {
			return e
		}
		defer permitLink(ctx, *fwPeer, port, *transport, *fwPin, true)()
	}
	type inbound struct {
		listener net.Listener
		port     uint16
	}
	listeners := make([]inbound, 0, len(mappings)+1)
	defer func() {
		for _, entry := range listeners {
			entry.listener.Close()
		}
	}()
	if !multi {
		listener, err := net.Listen("tcp", *public)
		if err != nil {
			return err
		}
		listeners = append(listeners, inbound{listener: listener})
	} else {
		for _, pair := range mappings {
			if *probeOnly {
				break
			}
			address := net.JoinHostPort(*bind, strconv.Itoa(pair.input))
			listener, err := customerListener(ctx, pair.input, address)
			if err != nil {
				return fmt.Errorf("%s: %w", address, err)
			}
			if editable {
				listener = trackPort(listener)
			}
			listeners = append(listeners, inbound{listener: listener, port: uint16(pair.target)})
		}
	}
	var pub []net.Listener
	if !*probeOnly && multi && *bind == "0.0.0.0" && ctx.Value(dispatchKey{}) == nil {
		for _, x := range listeners {
			pub = append(pub, x.listener)
		}
		if !editable {
			defer permitCustomers(ctx, root, pub)()
		}
	}
	if *control != "" && multi {
		l, e := speedListener(ctx, *control)
		if e != nil {
			return e
		}
		listeners = append(listeners, inbound{listener: l})
	}
	defer closeOnCancel(ctx, link)()
	for _, entry := range listeners {
		defer closeOnCancel(ctx, entry.listener)()
	}
	idle := make(chan idleConn, *queue)
	go sweepIdle(ctx, idle)
	handshakes := make(chan struct{}, *max)
	userSlots := make(chan struct{}, *max)
	addresses := make([]string, 0, len(listeners))
	for _, entry := range listeners {
		addresses = append(addresses, entry.listener.Addr().String())
	}
	log.Printf("Portal ready: Bridge %s, clients %s", link.Addr(), strings.Join(addresses, ", "))
	var served, missed, rejected, rejectedIP, idleClosed, down, up, renewSeq atomic.Uint64
	var ipMu sync.Mutex
	byIP := make(map[string]int)
	previousDown, previousUp, previousAt := uint64(0), uint64(0), time.Now()
	go pulse(ctx, func() {
		now := time.Now()
		d, u := down.Load(), up.Load()
		period := now.Sub(previousAt).Seconds()
		log.Printf("Portal ready=%d in_progress=%d served=%d no_ready=%d rejected=%d rejected_ip=%d idle_closed=%d down_mbps=%.1f up_mbps=%.1f",
			len(idle), len(userSlots), served.Load(), missed.Load(), rejected.Load(), rejectedIP.Load(), idleClosed.Load(),
			float64(d-previousDown)*8/period/1e6, float64(u-previousUp)*8/period/1e6)
		previousDown, previousUp, previousAt = d, u, now
	})
	go func() {
		for {
			conn, err := link.Accept()
			if err != nil {
				return
			}
			select {
			case handshakes <- struct{}{}:
			default:
				conn.Close()
				continue
			}
			go func(c net.Conn) {
				defer func() { <-handshakes }()
				c.SetDeadline(time.Now().Add(handshakeLimit))
				got := make([]byte, tokenLength)
				if _, err := io.ReadFull(c, got); err != nil || subtle.ConstantTimeCompare(got, linkProof(c, *transport, token)) != 1 {
					c.Close()
					return
				}

				response := authOK
				if multi {
					response = authMultiOK
				}
				if putByte(c, response) != nil {
					c.Close()
					return
				}
				expiry := time.Now().Add(spareLife(*transport, renewSeq.Add(1)))
				c.SetDeadline(expiry)
				select {
				case idle <- idleConn{c, expiry}:
				default:
					c.Close()
				}
			}(conn)
		}
	}()
	serve := func(entry inbound) error {
		for {
			c, err := entry.listener.Accept()
			if err != nil {
				return err
			}
			select {
			case userSlots <- struct{}{}:
			default:
				rejected.Add(1)
				saturated(c, ctx)
				c.Close()
				continue
			}
			var clientIP string
			if *perIP > 0 {
				clientIP, _, _ = net.SplitHostPort(c.RemoteAddr().String())
				ipMu.Lock()
				if byIP[clientIP] >= *perIP {
					ipMu.Unlock()
					rejectedIP.Add(1)
					<-userSlots
					c.Close()
					continue
				}
				byIP[clientIP]++
				ipMu.Unlock()
			}
			go func() {
				defer func() {
					c.Close()
					if *perIP > 0 {
						ipMu.Lock()
						byIP[clientIP]--
						if byIP[clientIP] == 0 {
							delete(byIP, clientIP)
						}
						ipMu.Unlock()
					}
					<-userSlots
				}()
				defer closeOnCancel(ctx, c)()
				end := attemptDeadline(c)
				wait := time.NewTimer(time.Until(end))
				defer wait.Stop()
				for {
					select {
					case <-ctx.Done():
						return
					case <-attemptStop(c):
						return
					case <-wait.C:
						missNotice(missed.Add(1))
						return
					case next := <-idle:
						if obsolete(c) || time.Now().After(end) {
							select {
							case idle <- next:
							default:
								next.conn.Close()
							}
							return
						}
						if time.Now().After(next.expires) {
							next.conn.Close()
							continue
						}
						next.conn.SetDeadline(time.Now().Add(min(4*time.Second, time.Until(end))))
						var writeErr error
						if multi {
							frame := [3]byte{openMultiStream}
							port := entry.port
							if a, ok := c.(*attempt45); ok && a.port > 0 {
								port = uint16(a.port)
							}
							binary.BigEndian.PutUint16(frame[1:], port)
							_, writeErr = next.conn.Write(frame[:])
						} else {
							writeErr = putByte(next.conn, openStream)
						}
						if writeErr != nil {
							next.conn.Close()
							continue
						}
						ready, err := readByte(next.conn)
						if err != nil || ready != targetOK {
							next.conn.Close()
							if ready == targetBusy {
								saturated(c, ctx)
								return
							}
							if ready == targetFailed {
								targetRefused(c)
								log.Print("Bridge could not connect to its target")
								return
							}
							continue
						}
						next.conn.SetDeadline(time.Time{})
						if !claim(c) {
							next.conn.Close()
							return
						}
						served.Add(1)
						defer next.conn.Close()
						if relay(ctx, c, next.conn, *streamIdle, &down, &up) {
							idleClosed.Add(1)
						}
						return
					}
				}
			}()
		}
	}
	failures := make(chan error, len(listeners))
	start := func(l net.Listener, n int) {
		go func() {
			if err := serve(inbound{l, uint16(n)}); !errors.Is(err, net.ErrClosed) {
				failures <- err
			}
		}()
	}
	for _, entry := range listeners {
		start(entry.listener, int(entry.port))
	}
	if editable && multi {
		defer watchPorts(ctx, root, pub, start)()
	}
	select {
	case <-ctx.Done():
		if owner.Err() == nil && ctx.Value(sharedKey{}) != nil {
			return errors.New("shared Cloudflare listener disconnected")
		}
		return nil
	case err := <-failures:
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
}

func sweepIdle(ctx context.Context, idle chan idleConn) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			for {
				select {
				case item := <-idle:
					item.conn.Close()
				default:
					return
				}
			}
		case now := <-ticker.C:
			for remaining := len(idle); remaining > 0; remaining-- {
				select {
				case candidate := <-idle:
					if !candidate.expires.After(now) {
						candidate.conn.Close()
						continue
					}
					select {
					case idle <- candidate:
					default:
						candidate.conn.Close()
					}
				default:
				}
			}
		}
	}
}

func bridge(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("bridge", flag.ContinueOnError)
	peer := fs.String("connect", "", "Portal host:port")
	target := fs.String("target", "127.0.0.1:6000", "legacy single-port local service host:port")
	portArg := fs.String("ports", "", "allow only these local TCP ports in multi-port mode")
	dir := fs.String("dir", "revlink-keys", "directory containing token and pin.txt")
	sni := fs.String("sni", "", "optional TLS SNI; must match Portal certificate")
	pool := fs.Int("pool", 32, "ready reverse sockets, independent of active streams")
	maxActive := fs.Int("active", 512, "maximum simultaneous target streams")
	streamIdle := fs.Duration("stream-idle", 2*time.Minute, "close streams with no payload in either direction; 0 disables")
	transport := transportFlag(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if _, _, err := net.SplitHostPort(*peer); err != nil {
		return fmt.Errorf("invalid --connect: %w", err)
	}
	name, err := normalizeSNI(*sni)
	if err != nil {
		return err
	}
	ports, err := parsePorts(*portArg)
	if err != nil {
		return err
	}
	var allowed map[uint16]bool
	if len(ports) > 0 {
		allowed, _ = portList(ports)
	}
	host, _, err := net.SplitHostPort(*target)
	if err != nil || (host != "127.0.0.1" && host != "::1") {
		return errors.New("--target must be a loopback address and port")
	}
	if !validIdle(*streamIdle) {
		return errors.New("stream-idle must be 0 or at least 1s")
	}
	if *pool < 1 || *pool > 128 || *maxActive < 1 || *maxActive > 1024 {
		return errors.New("pool must be 1..128 and active must be 1..1024")
	}
	token, err := loadToken(filepath.Join(*dir, "token"))
	if err != nil {
		return err
	}
	pinText, err := os.ReadFile(filepath.Join(*dir, "pin.txt"))
	if err != nil {
		return err
	}
	if rev, ok := ctx.Value(bridgeContextKey{}).(bridgeConfig); ok {
		token = rev.Key
		pinText = []byte(rev.Pin)
	}
	pin, err := hex.DecodeString(strings.TrimSpace(string(pinText)))
	if err != nil || len(pin) != sha256.Size {
		return errors.New("invalid certificate pin")
	}
	config := &tls.Config{MinVersion: tls.VersionTLS13, ServerName: name, InsecureSkipVerify: true,
		VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 {
				return errors.New("no Portal certificate")
			}
			leaf := state.PeerCertificates[0]
			now := time.Now()
			hash := sha256.Sum256(leaf.Raw)
			if now.Before(leaf.NotBefore) || now.After(leaf.NotAfter) ||
				subtle.ConstantTimeCompare(pin, hash[:]) != 1 {
				return errors.New("Portal certificate pin or validity check failed")
			}
			if name != "" && ctx.Value(bridgeContextKey{}) == nil {
				if err := leaf.VerifyHostname(name); err != nil {
					return fmt.Errorf("Portal SNI name check failed: %w", err)
				}
			}
			return nil
		}}
	dialer, err := newLinkDialer(ctx, *transport, *peer, tls.Dialer{Config: config, NetDialer: &net.Dialer{Timeout: handshakeLimit}}, token)
	if err != nil {
		return err
	}
	destination := *target
	if allowed != nil {
		destination = "127.0.0.1 ports " + formatPorts(ports)
	}
	log.Printf("Bridge dialing %s, target %s, ready goal %d, active limit %d, sni=%q", *peer, destination, *pool, *maxActive, name)
	var authenticated atomic.Bool
	var readyCount atomic.Int64
	var goal demandGate
	cfg, managed := ctx.Value(bridgeContextKey{}).(bridgeConfig)
	size := poolFor(*pool, managed && !cfg.Probe)
	size.ceiling = max(size.floor, min(readyCeiling, size.ceiling))
	goal.Store(int64(size.goal))
	var opened, full, failures, idleClosed atomic.Uint64
	active := make(chan struct{}, *maxActive)
	if size.ceiling > size.floor {
		go size.manage(ctx, &goal, &readyCount, active, &opened)
	}
	go pulse(ctx, func() {
		log.Printf("Bridge ready=%d goal=%d active=%d opened=%d full=%d target_errors=%d idle_closed=%d",
			readyCount.Load(), goal.Load(), len(active), opened.Load(), full.Load(), failures.Load(), idleClosed.Load())
	})
	for i := 0; i < size.ceiling; i++ {
		go func(worker int) {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Duration(worker%8) * 35 * time.Millisecond):
			}
			backoff := 300 * time.Millisecond
			for waitForDemand(ctx, worker, &goal) {
				err := bridgeOnce(ctx, *peer, *target, allowed, token, dialer, &authenticated, &readyCount, active, &opened, &full, &failures, *streamIdle, &idleClosed)
				if err != nil && !authenticated.Load() && reportReverseReady(ctx, err) {
					return
				}
				if err == nil {
					backoff = 300 * time.Millisecond
					continue
				}
				if errors.Is(err, errIdleRenew) {
					backoff = 300 * time.Millisecond
				} else if worker == 0 && ctx.Err() == nil {
					log.Printf("Bridge retry in %s: %v", backoff, err)
				}
				delay := time.NewTimer(backoff + time.Duration((worker*37)%220)*time.Millisecond)
				if !errors.Is(err, errIdleRenew) {
					ceiling := 15 * time.Second
					if worker == 0 {
						ceiling = 5 * time.Second
					}
					backoff = min(2*backoff, ceiling)
				}
				select {
				case <-ctx.Done():
					delay.Stop()
					return
				case <-delay.C:
				}
			}
		}(i)
	}
	<-ctx.Done()
	return nil
}

var errIdleRenew = errors.New("idle socket renewal")

func bridgeOnce(ctx context.Context, peer, target string, allowed map[uint16]bool, token []byte,
	dialer *linkDialer, authenticated *atomic.Bool, readyCount *atomic.Int64,
	active chan struct{}, opened, full, failures *atomic.Uint64, streamIdle time.Duration, idleClosed *atomic.Uint64) error {

	raw, err := dialer.DialContext(ctx, "tcp", peer)
	if err != nil {
		return err
	}
	c := raw
	owned := true
	cancelClose := closeOnCancel(ctx, c)
	defer func() {
		if owned {
			cancelClose()
			c.Close()
		}
	}()
	c.SetDeadline(time.Now().Add(handshakeLimit))
	if _, err = c.Write(linkProof(c, dialer.mode, token)); err != nil {
		return err
	}
	b, err := readByte(c)
	if err != nil {
		return err
	}
	expected := authOK
	if allowed != nil {
		expected = authMultiOK
	}
	if b != expected {
		return errors.New("Portal authentication or port mode mismatch")
	}
	if authenticated.CompareAndSwap(false, true) {
		reportReverseReady(ctx, nil)
		log.Print("Authenticated Portal TLS link")
	}
	idleStarted := time.Now()
	c.SetDeadline(idleStarted.Add(idleLifetime + time.Second))
	readyCount.Add(1)
	b, err = readByte(c)
	readyCount.Add(-1)
	if err != nil {
		var timeout net.Error
		if (errors.As(err, &timeout) && timeout.Timeout()) || (dialer.mode == "reality" && errors.Is(err, io.EOF) && time.Since(idleStarted) >= 37*time.Second) {
			return errIdleRenew
		}
		return err
	}
	c.SetDeadline(time.Now().Add(4 * time.Second))
	if allowed == nil {
		if b != openStream {
			return errors.New("unexpected Portal command")
		}
	} else {
		if b != openMultiStream {
			return errors.New("unexpected Portal multi-port command")
		}
		var address [2]byte
		if _, err = io.ReadFull(c, address[:]); err != nil {
			return err
		}
		port := binary.BigEndian.Uint16(address[:])
		if port == 0 {
			owned = false
			go func() { defer cancelClose(); speedTarget(c, dialer.mode) }()
			return nil
		}
		if !portAllowed(ctx, allowed, port) {
			failures.Add(1)
			_ = putByte(c, targetFailed)
			return fmt.Errorf("Portal requested unlisted local port %d", port)
		}
		destIP := "127.0.0.1"
		if rev, ok := ctx.Value(bridgeContextKey{}).(bridgeConfig); ok {
			if rev.Probe {
				putByte(c, targetFailed)
				return errors.New("benchmark only")
			}
			destIP = rev.Local
		}
		target = net.JoinHostPort(destIP, strconv.Itoa(int(port)))
	}
	select {
	case active <- struct{}{}:
	default:
		full.Add(1)
		_ = putByte(c, targetBusy)
		return errors.New("active stream limit reached")
	}
	release := true
	defer func() {
		if release {
			<-active
		}
	}()
	c.SetDeadline(time.Now().Add(4 * time.Second))
	dialerPlain := net.Dialer{Timeout: 3 * time.Second}
	dest, err := dialerPlain.DialContext(ctx, "tcp", target)
	if err != nil {
		failures.Add(1)
		_ = putByte(c, targetFailed)
		return err
	}
	if err = putByte(c, targetOK); err != nil {
		dest.Close()
		return err
	}
	c.SetDeadline(time.Time{})
	owned = false
	release = false
	opened.Add(1)
	go func() {
		defer func() { <-active; cancelClose(); c.Close(); dest.Close() }()
		if relay(ctx, c, dest, streamIdle, nil, nil) {
			idleClosed.Add(1)
		}
	}()
	return nil
}

func periodic(ctx context.Context, report func()) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			report()
		}
	}
}

func validIdle(d time.Duration) bool { return d == 0 || d >= time.Second }

type trackedWriter struct {
	queue   burstQueue
	dst     io.Writer
	start   time.Time
	last    *atomic.Int64
	total   *atomic.Uint64
	pending uint64
}

func (w *trackedWriter) Write(p []byte) (int, error) {
	busy := inFlight.Load() > int64(cap(bulkSlots))
	short := busy && w.queue.classify(len(p), time.Now())
	track := short
	if track {
		urgent.Add(1)
	}
	ticket := busy && !short && w.queue.turn && urgent.Load() > 0 && bulkTurn(bulkSlots)
	n, err := w.dst.Write(p)
	if ticket {
		<-bulkSlots
	}
	if track {
		urgent.Add(-1)
	}
	if n > 0 {
		w.pending += uint64(n)
		if w.pending >= 256<<10 {
			w.flush()
		}
		if !w.start.IsZero() {
			w.last.Store(int64(time.Since(w.start)))
		}
		if w.total != nil {
			w.total.Add(uint64(n))
		}
	}
	return n, err
}

func (w *trackedWriter) flush() {
	if w.pending != 0 {
		totalBytes.Add(w.pending)
		w.pending = 0
	}
}

var smallBuffers = sync.Pool{New: func() any { b := make([]byte, 4*1024); return &b }}
var copyBytes = 64 * 1024
var relayBuffers = sync.Pool{New: func() any {
	buf := make([]byte, copyBytes)
	return &buf
}}

type readerOnly struct{ io.Reader }

func relay(ctx context.Context, a, b net.Conn, idle time.Duration, toA, toB *atomic.Uint64) bool {
	inFlight.Add(1)
	defer inFlight.Add(-1)
	done := make(chan struct{})
	shutdown := sync.OnceFunc(func() { a.Close(); b.Close() })
	defer context.AfterFunc(ctx, shutdown)()
	var start time.Time
	if idle > 0 {
		start = time.Now()
	}
	var last atomic.Int64
	copyOne := func(dst, src net.Conn, total *atomic.Uint64) {
		w := trackedWriter{dst: dst, start: start, last: &last, total: total}
		defer w.flush()
		fast, err := tcpCopy(src, &w)
		if !fast {
			_, tlsRead := src.(*tls.Conn)
			buf := idleScratch()
			for {
				n, e := src.Read(*buf.p)
				if n > 0 {
					written, we := w.Write((*buf.p)[:n])
					if we != nil {
						err = we
						break
					}
					if written != n {
						err = io.ErrShortWrite
						break
					}
					buf.adjustRead(n, tlsRead)
				}
				if e != nil {
					if e != io.EOF {
						err = e
					}
					break
				}
			}
			buf.put()
		}

		if err == nil {
			if w, ok := dst.(interface{ CloseWrite() error }); ok {
				err = w.CloseWrite()
			} else {
				err = dst.Close()
			}
		}
		if err != nil {
			shutdown()
		}
	}
	var timer *time.Timer
	var mu sync.Mutex
	var stopped, expired bool
	if idle > 0 {
		mu.Lock()
		timer = time.AfterFunc(idle, func() {
			mu.Lock()
			if stopped {
				mu.Unlock()
				return
			}
			if left := idle - (time.Since(start) - time.Duration(last.Load())); left > 0 {
				timer.Reset(left)
				mu.Unlock()
				return
			}
			expired = true
			mu.Unlock()
			shutdown()
		})
		mu.Unlock()
	}
	go func() { defer close(done); copyOne(a, b, toA) }()
	copyOne(b, a, toB)
	<-done
	if timer != nil {
		mu.Lock()
		stopped = true
		timer.Stop()
		mu.Unlock()
	}
	return expired
}

func isLoopback(addr string) bool {
	h, _, err := net.SplitHostPort(addr)
	return err == nil && (h == "127.0.0.1" || h == "::1")
}
func benchServe(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("bench-serve", flag.ContinueOnError)
	address := fs.String("listen", "127.0.0.1:16001", "local benchmark target")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if !isLoopback(*address) {
		return errors.New("benchmark listener must be loopback")
	}
	buf := make([]byte, 65536)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/bench" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		deadline := time.Now().Add(65 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := w.Write(buf); err != nil {
				return
			}
		}
	})
	server := &http.Server{Addr: *address, Handler: handler, ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout: 70 * time.Second}
	defer closeOnCancel(ctx, server)()
	log.Printf("Benchmark HTTP target %s", *address)
	err := server.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
func bench(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("bench", flag.ContinueOnError)
	address := fs.String("connect", "127.0.0.1:16000", "test listener on Iran")
	duration := fs.Duration("duration", 30*time.Second, "streaming measurement duration")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if !isLoopback(*address) || *duration < time.Second || *duration > 60*time.Second {
		return errors.New("use loopback and duration between 1s and 60s")
	}
	connectStart := time.Now()
	ctx, cancel := context.WithTimeout(ctx, *duration+8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", "http://"+*address+"/bench", nil)
	if err != nil {
		return err
	}
	client := http.Client{Transport: &http.Transport{ResponseHeaderTimeout: 8 * time.Second}}
	response, err := client.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return fmt.Errorf("unexpected HTTP %d", response.StatusCode)
	}
	fmt.Printf("HTTP headers after %s\n", time.Since(connectStart).Round(time.Millisecond))
	start := time.Now()
	deadline := time.After(*duration)
	var received atomic.Int64
	done := make(chan error, 1)
	go func() {
		buf := make([]byte, 65536)
		for {
			n, err := response.Body.Read(buf)
			received.Add(int64(n))
			if err != nil {
				done <- err
				return
			}
		}
	}()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	previous, stamp := int64(0), start
	for {
		select {
		case <-ticker.C:
			now := time.Now()
			current := received.Load()
			fmt.Printf("%s %.1f Mbps\n", now.Format("15:04:05"), float64(current-previous)*8/now.Sub(stamp).Seconds()/1e6)
			previous, stamp = current, now
		case <-deadline:
			fmt.Printf("Average %.1f Mbps | received %d bytes\n", float64(received.Load())*8/time.Since(start).Seconds()/1e6, received.Load())
			return nil
		case err := <-done:
			return fmt.Errorf("stream ended early after %d bytes: %w", received.Load(), err)
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func benchMax(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("bench-max", flag.ContinueOnError)
	socket := fs.String("socket", "", "private speed socket")
	address := fs.String("connect", "127.0.0.1:16000", "local Portal client port")
	duration := fs.Duration("duration", 30*time.Second, "measurement duration")
	streams := fs.Int("streams", 4, "parallel independent TCP streams")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if !isLoopback(*address) || *duration < time.Second || *duration > 60*time.Second || *streams < 1 || *streams > 32 {
		return errors.New("use loopback, duration 1s..60s and streams 1..32")
	}
	ctx, cancel := context.WithTimeout(ctx, *duration+12*time.Second)
	defer cancel()
	client := &http.Client{Transport: &http.Transport{
		ResponseHeaderTimeout: 8 * time.Second, DisableKeepAlives: true, MaxConnsPerHost: *streams,
	}}
	if *socket != "" {
		if *streams > 32 || *duration > 30*time.Second {
			return errors.New("max 32 streams and 30 seconds")
		}
		client.Transport.(*http.Transport).DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", *socket)
		}
	}
	type endpoint struct {
		response *http.Response
		err      error
	}
	headers := make(chan endpoint, *streams)
	url := "http://" + *address + "/bench"
	launched := time.Now()
	for i := 0; i < *streams; i++ {
		go func() {
			req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
			if err != nil {
				headers <- endpoint{err: err}
				return
			}
			response, err := client.Do(req)
			headers <- endpoint{response: response, err: err}
		}()
	}
	responses := make([]*http.Response, 0, *streams)
	var failed int
	for i := 0; i < *streams; i++ {
		entry := <-headers
		if entry.err != nil {
			failed++
			log.Printf("Benchmark connection failed: %v", entry.err)
			continue
		}
		if entry.response.StatusCode != http.StatusOK {
			failed++
			log.Printf("Benchmark target HTTP %d", entry.response.StatusCode)
			entry.response.Body.Close()
			continue
		}
		responses = append(responses, entry.response)
	}
	defer func() {
		for _, response := range responses {
			response.Body.Close()
		}
	}()
	if len(responses) != *streams {
		return fmt.Errorf("only %d/%d streams reached the benchmark target (%d failed)", len(responses), *streams, failed)
	}
	if *socket != "" {
		paths := make(map[string]int)
		for _, r := range responses {
			m := r.Header.Get("X-RevLink-Transport")
			if !validMode(m) {
				return errors.New("invalid benchmark response")
			}
			paths[m]++
		}
		for _, m := range append(append([]string{}, modes...), "bound", "gre", "ipip", "cf-ws", "cf-grpc") {
			if paths[m] > 0 {
				fmt.Printf("Live link: %s (%d streams)\n", m, paths[m])
			}
		}
	}
	fmt.Printf("All %d streams received HTTP headers in %s\n", *streams, time.Since(launched).Round(time.Millisecond))
	if *socket != "" {
		go loadedSamples(ctx, *socket)
	}
	var received atomic.Uint64
	streamEnds := make(chan error, *streams)
	start := time.Now()
	for _, response := range responses {
		go func(body io.Reader) {
			buffer := make([]byte, 128*1024)
			for {
				n, err := body.Read(buffer)
				received.Add(uint64(n))
				if err != nil {
					streamEnds <- err
					return
				}
			}
		}(response.Body)
	}
	timer := time.NewTimer(*duration)
	ticker := time.NewTicker(time.Second)
	defer timer.Stop()
	defer ticker.Stop()
	previous, stamp := uint64(0), start
	var warmBytes uint64
	var warmAt time.Time
	minimum, maximum := 0.0, 0.0
	samples := 0
	for {
		select {
		case <-ticker.C:
			now := time.Now()
			current := received.Load()
			rate := float64(current-previous) * 8 / now.Sub(stamp).Seconds() / 1e6
			if samples == 0 || rate < minimum {
				minimum = rate
			}
			if samples == 0 || rate > maximum {
				maximum = rate
			}
			samples++
			if warmAt.IsZero() {
				warmAt = now
				warmBytes = current
			}
			fmt.Printf("%s  %7.1f Mbps aggregate\n", now.Format("15:04:05"), rate)
			previous, stamp = current, now
		case <-timer.C:
			current := received.Load()
			if current == 0 {
				return errors.New("benchmark received no payload")
			}
			if samples == 0 {
				minimum = float64(current) * 8 / time.Since(start).Seconds() / 1e6
				maximum = minimum
			}
			if !warmAt.IsZero() && time.Since(warmAt) > time.Second {
				fmt.Printf("Post-warmup %.1f Mbps | peak %.1f Mbps\n", float64(current-warmBytes)*8e-6/time.Since(warmAt).Seconds(), maximum)
			}
			fmt.Printf("Average %.1f Mbps | %d streams | observed 1s range %.1f..%.1f Mbps | received %d bytes\n",
				float64(current)*8/time.Since(start).Seconds()/1e6, *streams, minimum, maximum, current)
			return nil
		case err := <-streamEnds:
			return fmt.Errorf("a benchmark stream ended early after %d aggregate bytes: %w", received.Load(), err)
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
