package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	kcp "github.com/xtaci/kcp-go/v5"
)

// ICMP tunnel framing (ICMPv4 Echo):
//
//	client -> server: type 8 (Echo Request), code 0, id, seq, [c2s magic 4B], [KCP packet]
//	server -> client: type 0 (Echo Reply),   code 0, id, seq, [s2c magic 4B], [KCP packet]
//
// The kernel generates its own Echo Reply (carrying the request's c2s magic) for
// every Echo Request. Both sides ignore those replies because the magic does not
// match the expected direction, so unrelated pings on the host never enter a
// KCP session. The token-derived magic also isolates concurrently running
// tunnels and processes on the same host.

const (
	icmpHeaderLen   = 8
	icmpMagicLen    = 4
	icmpOverhead    = icmpHeaderLen + icmpMagicLen
	icmpEchoRequest = 8
	icmpEchoReply   = 0
	icmpKCPMin      = 24
)

func icmpMagics(token []byte) (c2s, s2c [4]byte) {
	derive := func(label string) [4]byte {
		h := sha256.New()
		h.Write([]byte(label))
		h.Write(token)
		sum := h.Sum(nil)
		var out [4]byte
		copy(out[:], sum[:4])
		return out
	}
	c2s = derive("rv-icmp-c2s")
	s2c = derive("rv-icmp-s2c")
	if c2s == s2c {
		s2c[0] ^= 0x5a
	}
	return c2s, s2c
}

func icmpChecksum(b []byte) uint16 {
	var sum uint32
	for len(b) >= 2 {
		sum += uint32(binary.BigEndian.Uint16(b))
		b = b[2:]
	}
	if len(b) > 0 {
		sum += uint32(b[0]) << 8
	}
	for sum>>16 != 0 {
		sum = (sum & 0xffff) + (sum >> 16)
	}
	return ^uint16(sum)
}

func icmpFrame(msgType byte, magic [4]byte, payload []byte) []byte {
	frame := make([]byte, icmpOverhead+len(payload))
	frame[0] = msgType
	copy(frame[icmpHeaderLen:], magic[:])
	copy(frame[icmpOverhead:], payload)
	binary.BigEndian.PutUint16(frame[2:4], icmpChecksum(frame))
	return frame
}

func ipv4Addr(ip net.IP) (netip.Addr, bool) {
	if v4 := ip.To4(); v4 != nil {
		return netip.AddrFrom4([4]byte{v4[0], v4[1], v4[2], v4[3]}), true
	}
	return netip.Addr{}, false
}

func addrv4(a netip.Addr) netip.Addr {
	if a.Is4In6() {
		return a.Unmap()
	}
	return a
}

func icmpAddrIP(a net.Addr) (netip.Addr, bool) {
	if a == nil {
		return netip.Addr{}, false
	}
	var ip net.IP
	switch v := a.(type) {
	case *net.IPAddr:
		if v != nil {
			ip = v.IP
		}
	case *net.TCPAddr:
		if v != nil {
			ip = v.IP
		}
	case *net.UDPAddr:
		if v != nil {
			ip = v.IP
		}
	default:
		host := a.String()
		if h, _, e := net.SplitHostPort(host); e == nil {
			host = h
		}
		ip = net.ParseIP(host)
	}
	if ip == nil {
		return netip.Addr{}, false
	}
	return ipv4Addr(ip)
}

func ipAddrOf(a netip.Addr) *net.IPAddr {
	a = addrv4(a)
	return &net.IPAddr{IP: net.IP(a.AsSlice())}
}

type icmpPacketIO interface {
	ReadFrom(p []byte) (int, net.Addr, error)
	WriteTo(p []byte, dst net.Addr) (int, error)
	Close() error
	LocalAddr() net.Addr
}

type icmpKey struct {
	peer netip.Addr
	conv uint32
}

type icmpMux struct {
	io   icmpPacketIO
	c2s  [4]byte
	s2c  [4]byte
	tx   [4]byte
	rx   [4]byte
	txT  byte
	rxT  byte
	isL  bool
	peer netip.Addr

	mu       sync.Mutex
	conns    map[icmpKey]*icmpStream
	closed   atomic.Bool
	done     chan struct{}
	acceptCh chan *icmpStream
	once     sync.Once
}

func newICMPMux(io icmpPacketIO, token []byte, listener bool, peer netip.Addr) *icmpMux {
	c2s, s2c := icmpMagics(token)
	m := &icmpMux{io: io, c2s: c2s, s2c: s2c, isL: listener, peer: addrv4(peer), conns: make(map[icmpKey]*icmpStream), done: make(chan struct{})}
	if listener {
		m.tx, m.rx = s2c, c2s
		m.txT, m.rxT = icmpEchoReply, icmpEchoRequest
		m.acceptCh = make(chan *icmpStream, 1024)
	} else {
		m.tx, m.rx = c2s, s2c
		m.txT, m.rxT = icmpEchoRequest, icmpEchoReply
	}
	return m
}

func (m *icmpMux) start() { go m.readLoop() }

func (m *icmpMux) readLoop() {
	buf := make([]byte, 65536)
	for {
		n, from, err := m.io.ReadFrom(buf)
		if err != nil {
			if m.closed.Load() || errors.Is(err, net.ErrClosed) {
				return
			}
			select {
			case <-m.done:
				return
			default:
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			// ICMP sockets can surface transient asynchronous errors (for
			// example a queued ICMP error from an earlier probe). Keep the
			// shared endpoint alive unless it was explicitly closed.
			time.Sleep(10 * time.Millisecond)
			continue
		}
		m.handle(buf[:n], from)
	}
}

func (m *icmpMux) handle(b []byte, from net.Addr) {
	if len(b) < icmpOverhead+4 || b[0] != m.rxT || b[1] != 0 {
		return
	}
	if !bytes.Equal(b[icmpHeaderLen:icmpOverhead], m.rx[:]) {
		return
	}
	peer, ok := icmpAddrIP(from)
	if !ok {
		return
	}
	if !m.isL && peer != m.peer {
		return
	}
	payload := b[icmpOverhead:]
	conv := binary.LittleEndian.Uint32(payload[:4])
	key := icmpKey{peer, conv}

	m.mu.Lock()
	if m.closed.Load() {
		m.mu.Unlock()
		return
	}
	st := m.conns[key]
	created := false
	if st == nil {
		if !m.isL {
			m.mu.Unlock()
			return
		}
		if len(payload) < icmpKCPMin {
			m.mu.Unlock()
			return
		}
		st = newICMPStream(m, key, conv)
		m.conns[key] = st
		created = true
	}
	m.mu.Unlock()

	st.enqueue(payload)
	if created {
		select {
		case m.acceptCh <- st:
		case <-m.done:
			st.Close()
		default:
			// Backlog full: KCP will retransmit once the stream is admitted.
			st.Close()
		}
	}
}

func (m *icmpMux) send(payload []byte, dst netip.Addr) error {
	if m.closed.Load() {
		return net.ErrClosed
	}
	dst = addrv4(dst)
	if !dst.Is4() {
		return errors.New("ICMP tunnel requires IPv4")
	}
	frame := icmpFrame(m.txT, m.tx, payload)
	if _, err := m.io.WriteTo(frame, ipAddrOf(dst)); err != nil {
		if m.closed.Load() {
			return net.ErrClosed
		}
		return err
	}
	return nil
}

func (m *icmpMux) remove(key icmpKey, st *icmpStream) {
	m.mu.Lock()
	if m.conns[key] == st {
		delete(m.conns, key)
	}
	m.mu.Unlock()
}

func (m *icmpMux) newDialStream() (*icmpStream, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed.Load() {
		return nil, net.ErrClosed
	}
	var r [4]byte
	for range 64 {
		if _, err := rand.Read(r[:]); err != nil {
			return nil, err
		}
		conv := binary.LittleEndian.Uint32(r[:])
		if conv == 0 {
			continue
		}
		key := icmpKey{m.peer, conv}
		if _, exists := m.conns[key]; exists {
			continue
		}
		st := newICMPStream(m, key, conv)
		m.conns[key] = st
		return st, nil
	}
	return nil, errors.New("could not allocate an ICMP conversation id")
}

func (m *icmpMux) Close() error {
	var err error
	m.once.Do(func() {
		m.mu.Lock()
		m.closed.Store(true)
		close(m.done)
		streams := make([]*icmpStream, 0, len(m.conns))
		for _, st := range m.conns {
			streams = append(streams, st)
		}
		m.mu.Unlock()
		err = m.io.Close()
		for _, st := range streams {
			st.Close()
		}
	})
	return err
}

type icmpStream struct {
	mux        *icmpMux
	key        icmpKey
	conv       uint32
	remoteAddr *net.IPAddr
	in         chan []byte
	done       chan struct{}
	closed     atomic.Bool
	once       sync.Once
}

func newICMPStream(m *icmpMux, key icmpKey, conv uint32) *icmpStream {
	return &icmpStream{mux: m, key: key, conv: conv, remoteAddr: ipAddrOf(key.peer), in: make(chan []byte, 512), done: make(chan struct{})}
}

func (s *icmpStream) enqueue(p []byte) {
	if s.closed.Load() {
		return
	}
	cp := append([]byte(nil), p...)
	select {
	case s.in <- cp:
	default:
	}
}

func (s *icmpStream) ReadFrom(p []byte) (int, net.Addr, error) {
	select {
	case b := <-s.in:
		n := copy(p, b)
		return n, s.remoteAddr, nil
	case <-s.done:
		return 0, nil, net.ErrClosed
	}
}

func (s *icmpStream) WriteTo(p []byte, _ net.Addr) (int, error) {
	if s.closed.Load() {
		return 0, net.ErrClosed
	}
	if err := s.mux.send(p, s.key.peer); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (s *icmpStream) Close() error {
	s.once.Do(func() {
		s.closed.Store(true)
		close(s.done)
		s.mux.remove(s.key, s)
	})
	return nil
}

func (s *icmpStream) LocalAddr() net.Addr              { return s.mux.io.LocalAddr() }
func (s *icmpStream) SetDeadline(time.Time) error      { return nil }
func (s *icmpStream) SetReadDeadline(time.Time) error  { return nil }
func (s *icmpStream) SetWriteDeadline(time.Time) error { return nil }

func icmpPrivilegeHint(err error) error {
	text := strings.ToLower(err.Error())
	if os.IsPermission(err) || strings.Contains(text, "permission") || strings.Contains(text, "not permitted") ||
		strings.Contains(text, "access is denied") || strings.Contains(text, "requires elevation") || strings.Contains(text, "privilege") {
		return fmt.Errorf("ICMP tunnel requires root or CAP_NET_RAW: %w", err)
	}
	return fmt.Errorf("ICMP raw socket: %w", err)
}

func openICMPRaw(bind string) (icmpPacketIO, error) {
	pc, err := net.ListenPacket("ip4:icmp", bind)
	if err != nil {
		return nil, icmpPrivilegeHint(err)
	}
	if s, ok := pc.(interface{ SetReadBuffer(int) error }); ok {
		_ = s.SetReadBuffer(4 << 20)
	}
	if s, ok := pc.(interface{ SetWriteBuffer(int) error }); ok {
		_ = s.SetWriteBuffer(4 << 20)
	}
	return pc, nil
}

func resolveICMPHost(host string) (netip.Addr, error) {
	if host == "" {
		return netip.Addr{}, errors.New("missing ICMP peer IPv4")
	}
	ip, err := net.ResolveIPAddr("ip4", host)
	if err != nil {
		// Fall back to plain IPv4 parsing when DNS is unnecessary/offline.
		parsed := net.ParseIP(host)
		if parsed == nil {
			return netip.Addr{}, fmt.Errorf("invalid ICMP peer %q: %w", host, err)
		}
		ip = &net.IPAddr{IP: parsed}
	}
	a, ok := ipv4Addr(ip.IP)
	if !ok {
		return netip.Addr{}, errors.New("ICMP tunnel requires an IPv4 peer")
	}
	return a, nil
}

type icmpAddr string

func (a icmpAddr) Network() string { return "icmp" }
func (a icmpAddr) String() string  { return string(a) }

type icmpListen struct {
	mux  *icmpMux
	addr net.Addr
}

func newICMPListen(addr string, token []byte) (*icmpListen, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	bind := "0.0.0.0"
	if host != "" {
		ip, err := net.ResolveIPAddr("ip4", host)
		if err != nil {
			parsed := net.ParseIP(host)
			if parsed == nil {
				return nil, fmt.Errorf("invalid ICMP bind address %q: %w", host, err)
			}
			ip = &net.IPAddr{IP: parsed}
		}
		a, ok := ipv4Addr(ip.IP)
		if !ok {
			return nil, errors.New("ICMP tunnel requires an IPv4 bind address")
		}
		bind = a.String()
	}
	pc, err := openICMPRaw(bind)
	if err != nil {
		return nil, err
	}
	m := newICMPMux(pc, token, true, netip.Addr{})
	m.start()
	return &icmpListen{mux: m, addr: icmpAddr(addr)}, nil
}

func (l *icmpListen) Accept() (net.Conn, error) {
	for {
		select {
		case <-l.mux.done:
			return nil, net.ErrClosed
		case st := <-l.mux.acceptCh:
			if st.closed.Load() {
				continue
			}
			u, err := kcp.NewConn4(st.conv, st.remoteAddr, nil, 0, 0, true, st)
			if err != nil {
				st.Close()
				return nil, err
			}
			tuneSession("icmp", u)
			return &delayed{Conn: gameConn("icmp", u)}, nil
		}
	}
}

func (l *icmpListen) Close() error   { return l.mux.Close() }
func (l *icmpListen) Addr() net.Addr { return l.addr }

type icmpClient struct {
	mux      *icmpMux
	addr     string
	peer     netip.Addr
	closeCtx func() bool
}

func newICMPClient(peer string, token []byte) (*icmpClient, error) {
	host, _, err := net.SplitHostPort(peer)
	if err != nil {
		return nil, err
	}
	ip, err := resolveICMPHost(host)
	if err != nil {
		return nil, err
	}
	pc, err := openICMPRaw("0.0.0.0")
	if err != nil {
		return nil, err
	}
	m := newICMPMux(pc, token, false, ip)
	m.start()
	return &icmpClient{mux: m, addr: peer, peer: ip}, nil
}

func (c *icmpClient) Close() error { return c.mux.Close() }

func (c *icmpClient) dial() (net.Conn, error) {
	st, err := c.mux.newDialStream()
	if err != nil {
		return nil, err
	}
	u, err := kcp.NewConn4(st.conv, st.remoteAddr, nil, 0, 0, true, st)
	if err != nil {
		st.Close()
		return nil, err
	}
	tuneSession("icmp", u)
	return &delayed{Conn: gameConn("icmp", u)}, nil
}

func (l *linkListener) startICMP(addr string, cfg *tls.Config, token []byte) error {
	il, err := newICMPListen(addr, token)
	if err != nil {
		return err
	}
	l.extra = append(l.extra, il)
	go func() {
		for {
			c, err := il.Accept()
			if err != nil {
				l.cancel()
				return
			}
			l.deliver(tls.Server(c, cfg))
		}
	}()
	return nil
}

// attachICMPContext closes a dialer's shared raw socket when the owning
// context ends, even if no individual DialContext call is in flight.
func attachICMPContext(ctx context.Context, c *icmpClient) {
	c.closeCtx = context.AfterFunc(ctx, func() { _ = c.Close() })
}

var _ net.PacketConn = (*icmpStream)(nil)
var _ net.Listener = (*icmpListen)(nil)
