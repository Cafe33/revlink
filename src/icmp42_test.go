package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"errors"
	"io"
	"math/big"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestICMPFraming(t *testing.T) {
	token := bytes.Repeat([]byte{0x3c}, 32)
	c2s, s2c := icmpMagics(token)
	if c2s == s2c {
		t.Fatal("direction magic collision")
	}
	other, _ := icmpMagics(bytes.Repeat([]byte{0x3d}, 32))
	if c2s == other {
		t.Fatal("token magic did not change")
	}
	payload := []byte("kcp-payload")
	frame := icmpFrame(icmpEchoRequest, c2s, payload)
	if frame[0] != 8 || frame[1] != 0 || !bytes.Equal(frame[8:12], c2s[:]) || !bytes.Equal(frame[12:], payload) {
		t.Fatalf("bad frame % x", frame)
	}
	if got := icmpChecksum(frame); got != 0 {
		t.Fatalf("checksum does not verify: %#x", got)
	}
	odd := icmpFrame(icmpEchoReply, s2c, []byte{1, 2, 3})
	if icmpChecksum(odd) != 0 {
		t.Fatal("odd checksum does not verify")
	}
	if len(odd) != icmpOverhead+3 || odd[0] != 0 {
		t.Fatal("bad reply frame")
	}
}

func TestICMPPrivilegeHint(t *testing.T) {
	err := icmpPrivilegeHint(errors.New("listen ip4:icmp: socket: operation not permitted"))
	if err == nil || !bytes.Contains([]byte(err.Error()), []byte("CAP_NET_RAW")) {
		t.Fatalf("missing privilege hint: %v", err)
	}
}

func TestICMPModeWiring(t *testing.T) {
	if !validMode("icmp") || !isICMP("icmp") || isKCP("icmp") || isWeb("icmp") || cloudMode("icmp") {
		t.Fatal("icmp classified incorrectly")
	}
	if label("icmp") != "ICMP + TLS" {
		t.Fatal(label("icmp"))
	}
	p := pair{IP: "192.0.2.2", Iran: "198.51.100.1", Base: 21000, Split: true}
	if p.port("icmp", false) != 0 || p.port("icmp", true) != 0 || p.addr("icmp") != "192.0.2.2:0" || p.reverseAddr("icmp") != "0.0.0.0:0" {
		t.Fatal("icmp port layout changed")
	}
	// The frozen wire layout must not grow an ICMP slot.
	for _, m := range portModes {
		if m == "icmp" {
			t.Fatal("icmp entered frozen portModes")
		}
	}
}

func TestICMPFirewallRule(t *testing.T) {
	const tag = "revlink-v42-portal-0123456789ab-icmp-0"
	for _, backend := range []string{"iptables", "firewalld", "nft"} {
		t.Run(backend, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "revlink-v42-portal-0123456789ab")
			if err := os.Mkdir(root, 0700); err != nil {
				t.Fatal(err)
			}
			active := false
			f := firewall{root, backend, func(bin string, args ...string) (string, error) {
				s := strings.Join(args, " ")
				switch {
				case strings.Contains(s, "--query-rich-rule="):
					if active {
						return "yes", nil
					}
					return "no", errors.New("absent")
				case strings.Contains(s, "--add-rich-rule="), strings.Contains(s, "--remove-rich-rule="):
					if !strings.Contains(s, `protocol value="icmp"`) || strings.Contains(s, "port port") {
						return "", errors.New("bad firewalld rule: " + s)
					}
					active = strings.Contains(s, "--add-rich-rule=")
					return "", nil
				case strings.Contains(s, "-C INPUT"):
					if active {
						return "", nil
					}
					return "Bad rule", errors.New("absent")
				case strings.Contains(s, "-I INPUT"), strings.Contains(s, "-D INPUT"):
					want := "-s 198.51.100.1/32 -p icmp --icmp-type echo-request -m comment --comment " + tag + " -j ACCEPT"
					if !strings.Contains(s, want) || strings.Contains(s, "--dport") {
						return "", errors.New("bad iptables rule: " + s)
					}
					active = strings.Contains(s, "-I INPUT")
					return "", nil
				case strings.Contains(s, "list chain"):
					if active {
						return "icmp type echo-request ip saddr 198.51.100.1 accept comment \"" + tag + "\" # handle 41", nil
					}
					return "", nil
				case strings.Contains(s, "insert rule"):
					want := "ip saddr 198.51.100.1 icmp type echo-request accept comment \"" + tag + "\""
					if !strings.Contains(s, want) || strings.Contains(s, "dport") {
						return "", errors.New("bad nft rule: " + s)
					}
					active = true
					return "", nil
				case strings.Contains(s, "delete rule"):
					if !strings.Contains(s, "handle 41") {
						return "", errors.New("bad nft delete: " + s)
					}
					active = false
					return "", nil
				}
				return "", errors.New("unexpected firewall command: " + bin + " " + s)
			}}
			// Validation rejects ICMP rules carrying TCP/UDP ports or simulators.
			if ok, err := f.apply(rule{backend, "198.51.100.1", "icmp", 20000, 20000}, true); err == nil || ok {
				t.Fatal("icmp rule with port accepted")
			}
			if ok, err := f.apply(rule{backend, "198.51.100.1", "icmp", 0, 0}, true); err != nil || !ok || !active {
				t.Fatalf("apply icmp: %v %v", ok, err)
			}
			if ok, err := f.apply(rule{backend, "198.51.100.1", "icmp", 0, 0}, false); err != nil || !ok || active {
				t.Fatalf("remove icmp: %v %v", ok, err)
			}

			p := pair{IP: "192.0.2.2", Iran: "198.51.100.1", Base: 21000, Split: true}
			ctx := context.WithValue(context.Background(), fwKey{}, f)
			off := permit(ctx, p, "icmp")
			if !active {
				t.Fatal("permit icmp did not install the rule")
			}
			if _, err := os.Stat(filepath.Join(root, "firewall-icmp.json")); err != nil {
				t.Fatal("missing firewall state", err)
			}
			off2 := permit(ctx, p, "icmp")
			off()
			if !active {
				t.Fatal("shared icmp rule removed while still in use")
			}
			off2()
			off2()
			if active {
				t.Fatal("icmp rule leaked")
			}
			if _, err := os.Stat(filepath.Join(root, "firewall-icmp.json")); !os.IsNotExist(err) {
				t.Fatal("firewall state leaked")
			}
		})
	}
}

type memPacket struct {
	b    []byte
	from net.Addr
}

type memIO struct {
	addr   net.Addr
	peer   *memIO
	in     chan memPacket
	closed chan struct{}
	once   sync.Once
}

func newMemPair() (*memIO, *memIO) {
	a := &memIO{addr: &net.IPAddr{IP: net.IPv4(127, 0, 0, 2)}, in: make(chan memPacket, 256), closed: make(chan struct{})}
	b := &memIO{addr: &net.IPAddr{IP: net.IPv4(127, 0, 0, 1)}, in: make(chan memPacket, 256), closed: make(chan struct{})}
	a.peer, b.peer = b, a
	return a, b
}

func (m *memIO) ReadFrom(p []byte) (int, net.Addr, error) {
	select {
	case pk := <-m.in:
		return copy(p, pk.b), pk.from, nil
	case <-m.closed:
		return 0, nil, net.ErrClosed
	}
}

func (m *memIO) WriteTo(p []byte, _ net.Addr) (int, error) {
	cp := append([]byte(nil), p...)
	select {
	case <-m.closed:
		return 0, net.ErrClosed
	default:
	}
	select {
	case m.peer.in <- memPacket{cp, m.addr}:
		return len(p), nil
	case <-m.peer.closed:
		return 0, net.ErrClosed
	}
}

func (m *memIO) Close() error {
	m.once.Do(func() { close(m.closed) })
	return nil
}

func (m *memIO) LocalAddr() net.Addr { return m.addr }

// inject delivers a packet to the endpoint as if it came from the peer path.
func (m *memIO) inject(b []byte, from net.Addr) {
	select {
	case m.in <- memPacket{append([]byte(nil), b...), from}:
	case <-m.closed:
	}
}

func testTLSCert(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "icmp-test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func TestICMPMuxInMemory(t *testing.T) {
	token := bytes.Repeat([]byte{0x71}, 32)
	srvIO, cliIO := newMemPair()
	// srvIO.addr is the server address seen by the client (127.0.0.2);
	// cliIO.addr is the client address seen by the server (127.0.0.1).
	clientIP := netip.MustParseAddr("127.0.0.2")
	clientAddr := &net.IPAddr{IP: net.IPv4(127, 0, 0, 1)}
	srv := newICMPMux(srvIO, token, true, netip.Addr{})
	cli := newICMPMux(cliIO, token, false, clientIP)
	srv.start()
	cli.start()
	defer srv.Close()
	defer cli.Close()
	ln := &icmpListen{mux: srv, addr: icmpAddr("test")}
	cert := testTLSCert(t)
	cfg := &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}
	ccfg := &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS13}

	accepted := make(chan net.Conn, 4)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			sc := tls.Server(c, cfg)
			hs, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			err = sc.HandshakeContext(hs)
			cancel()
			if err != nil {
				sc.Close()
				continue
			}
			accepted <- sc
		}
	}()
	client := &icmpClient{mux: cli, peer: clientIP, addr: "127.0.0.2:0"}

	// Junk, kernel-style auto replies, and unrelated pings must not create
	// or disturb streams.
	c2s, s2c := icmpMagics(token)
	srvIO.inject(icmpFrame(icmpEchoReply, c2s, []byte{1, 2, 3}), clientAddr) // kernel echo of our request
	srvIO.inject(icmpFrame(icmpEchoRequest, [4]byte{9, 9, 9, 9}, make([]byte, 32)), clientAddr)
	cliIO.inject(icmpFrame(icmpEchoRequest, c2s, make([]byte, 32)), srvIO.addr)
	cliIO.inject(icmpFrame(icmpEchoReply, [4]byte{8, 8, 8, 8}, make([]byte, 32)), srvIO.addr)
	cliIO.inject(icmpFrame(icmpEchoReply, c2s, make([]byte, 32)), srvIO.addr)  // kernel echo reply seen by client
	srvIO.inject(icmpFrame(icmpEchoRequest, c2s, []byte{1, 2, 3}), clientAddr) // short KCP
	// Reply from the wrong peer address must be ignored by the client.
	cliIO.inject(icmpFrame(icmpEchoReply, s2c, make([]byte, 32)), &net.IPAddr{IP: net.IPv4(192, 0, 2, 9)})

	// A non-matching conversation id on the client must be ignored.
	unknown := make([]byte, icmpKCPMin)
	binary.LittleEndian.PutUint32(unknown, 0xfeedface)
	cliIO.inject(icmpFrame(icmpEchoReply, s2c, unknown), srvIO.addr)

	run := func(i int) {
		c, err := client.dial()
		if err != nil {
			t.Errorf("dial %d: %v", i, err)
			return
		}
		defer c.Close()
		tc := tls.Client(c, ccfg)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := tc.HandshakeContext(ctx); err != nil {
			t.Errorf("handshake %d: %v", i, err)
			return
		}
		msg := bytes.Repeat([]byte{byte('a' + i)}, 200000)
		go func() {
			if _, err := tc.Write(msg); err != nil {
				t.Errorf("write %d: %v", i, err)
			}
		}()
		var sc net.Conn
		select {
		case sc = <-accepted:
		case <-time.After(5 * time.Second):
			t.Errorf("accept %d timeout", i)
			return
		}
		defer sc.Close()
		sc.SetDeadline(time.Now().Add(5 * time.Second))
		buf := make([]byte, len(msg))
		if _, err := io.ReadFull(sc, buf); err != nil {
			t.Errorf("server read %d: %v", i, err)
			return
		}
		if _, err := sc.Write(buf); err != nil {
			t.Errorf("server write %d: %v", i, err)
			return
		}
		got := make([]byte, len(msg))
		if _, err := io.ReadFull(tc, got); err != nil || !bytes.Equal(got, msg) {
			t.Errorf("echo %d: len=%d err=%v", i, len(got), err)
		}
	}
	for i := 0; i < 4; i++ {
		done := make(chan struct{})
		go func() { run(i); close(done) }()
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			t.Fatalf("stream %d stuck", i)
		}
	}
}

// icmpLoopbackReady probes whether this host permits raw ICMP sockets and
// delivers raw-to-raw ICMP between two endpoints on loopback. Unprivileged
// hosts fail the first check; some platforms (notably Windows loopback) fail
// the second. Real ICMP listening is only available when this succeeds.
func icmpLoopbackReady() error {
	icmpTest.mu.Lock()
	defer icmpTest.mu.Unlock()
	if icmpTest.done {
		return icmpTest.err
	}
	icmpTest.done = true
	icmpTest.err = func() error {
		token := make([]byte, 32)
		if _, err := rand.Read(token); err != nil {
			return err
		}
		l, err := newICMPListen("127.0.0.1:0", token)
		if err != nil {
			return err
		}
		defer l.Close()
		c, err := newICMPClient("127.0.0.1:0", token)
		if err != nil {
			return err
		}
		defer c.Close()
		st, err := c.mux.newDialStream()
		if err != nil {
			return err
		}
		defer st.Close()
		probe := make([]byte, icmpKCPMin)
		copy(probe[4:], []byte("loopback-probe"))
		binary.LittleEndian.PutUint32(probe[:4], st.conv)
		if _, err := st.WriteTo(probe, nil); err != nil {
			return err
		}
		select {
		case srv := <-l.mux.acceptCh:
			defer srv.Close()
			reply := make([]byte, icmpKCPMin)
			copy(reply[4:], []byte("loopback-reply"))
			binary.LittleEndian.PutUint32(reply[:4], st.conv)
			if _, err := srv.WriteTo(reply, nil); err != nil {
				return err
			}
		case <-time.After(600 * time.Millisecond):
			return errors.New("ICMP loopback echo request not delivered to raw listener")
		}
		buf := make([]byte, 2048)
		got := make(chan error, 1)
		go func() {
			n, _, err := st.ReadFrom(buf)
			if err == nil && (n < 4 || binary.LittleEndian.Uint32(buf[:4]) != st.conv || !bytes.Contains(buf[:n], []byte("loopback-reply"))) {
				err = errors.New("unexpected ICMP loopback reply")
			}
			got <- err
		}()
		select {
		case err := <-got:
			return err
		case <-time.After(600 * time.Millisecond):
			return errors.New("ICMP loopback echo reply not delivered to raw client")
		}
	}()
	return icmpTest.err
}

var icmpTest struct {
	mu   sync.Mutex
	done bool
	err  error
}

// TestICMPRawTunnel exercises the full raw ICMP path when the host allows
// local raw ICMP delivery; otherwise it is skipped.
func TestICMPRawTunnel(t *testing.T) {
	if err := icmpLoopbackReady(); err != nil {
		t.Skipf("raw ICMP loopback unavailable: %v", err)
	}
	token := make([]byte, 32)
	if _, err := rand.Read(token); err != nil {
		t.Fatal(err)
	}
	l, err := newICMPListen("127.0.0.1:0", token)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	c, err := newICMPClient("127.0.0.1:0", token)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	cert := testTLSCert(t)
	cfg := &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}
	ccfg := &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS13}
	accepted := make(chan net.Conn, 2)
	go func() {
		for {
			raw, err := l.Accept()
			if err != nil {
				return
			}
			sc := tls.Server(raw, cfg)
			hs, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			err = sc.HandshakeContext(hs)
			cancel()
			if err != nil {
				sc.Close()
				continue
			}
			accepted <- sc
		}
	}()
	raw, err := c.dial()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	tc := tls.Client(raw, ccfg)
	hs, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := tc.HandshakeContext(hs); err != nil {
		t.Fatal(err)
	}
	var sc net.Conn
	select {
	case sc = <-accepted:
	case <-time.After(5 * time.Second):
		t.Fatal("accept timeout")
	}
	defer sc.Close()
	msg := bytes.Repeat([]byte{0x5a}, 65536)
	go tc.Write(msg)
	sc.SetDeadline(time.Now().Add(5 * time.Second))
	buf := make([]byte, len(msg))
	if _, err := io.ReadFull(sc, buf); err != nil {
		t.Fatal(err)
	}
	if _, err := sc.Write(buf); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(msg))
	if _, err := io.ReadFull(tc, got); err != nil || !bytes.Equal(got, msg) {
		t.Fatalf("echo failed: %v", err)
	}
}
