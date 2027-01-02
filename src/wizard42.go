package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"

	"path/filepath"

	"strconv"
	"strings"

	"time"
)

func freshBase() (int, error) {
	for range 64 {
		var b [2]byte
		if _, e := rand.Read(b[:]); e != nil {
			return 0, e
		}
		base := 10000 + ((int(b[0])<<8 | int(b[1])) % 55533)
		ok := true
		for i := 0; i <= 3; i++ {
			addr := "0.0.0.0:" + strconv.Itoa(base+i)
			if i <= 1 {
				l, e := net.Listen("tcp4", addr)
				if e != nil {
					ok = false
					break
				}
				l.Close()
			}
			if i > 0 {
				u, e := net.ListenPacket("udp4", addr)
				if e != nil {
					ok = false
					break
				}
				u.Close()
			}
		}
		if ok {
			return base, nil
		}
	}
	return 0, errors.New("no available port block")
}
func showCode(p pair) {
	if p.Split && p.Compact {
		pairCard(p)
		return
	}
	if p.Split {
		fmt.Printf("Kharej %s | Iran %s | Pair TCP %d | automatic host firewall on both sides (see journal)\n  Protocol     Direct   Reverse\n%s\n", p.IP, p.Iran, p.Base, p.portSummary())
		fmt.Println("Check provider ACLs and Iran inbound ports. ICMP + TLS needs root or CAP_NET_RAW and peer ICMP echo. Private code expires", time.Unix(p.Until, 0).UTC().Format(time.RFC3339))
		fmt.Println(gold(p.encode()))
		return
	}
	if p.cloud() {
		fmt.Println("  Origin HTTPS port", p.Base)
		fmt.Println(gold(p.encode()))
		return
	} else {
		fmt.Printf("Kharej %s | allow TCP %d-%d and UDP %d-%d from the Iran peer only.\n", p.IP, p.Base, p.Base+1, p.Base+1, p.Base+3)
	}
	fmt.Println("Private pairing code. Share only with your Iran server. Expires", time.Unix(p.Until, 0).UTC().Format(time.RFC3339))
	if p.Iran != "" {
		fmt.Printf("  Iran return TCP %d / Link %d / Balancer blocks %d-%d (peer only)\n", p.Base, p.Base+1, p.Base+1, p.Base+11)
	}
	fmt.Println(gold(p.encode()))
}
func createAgent() error           { return createAgentFor(false) }
func createAgentFor(cf bool) error { return createFor(cf, "") }
func (m *menuReader) createUnified() error {
	layoutTitle("NEW TUNNEL", "Kharej")
	fmt.Println(muted("  Hostnames only, no scheme or path. Enter skips optional fields."))
	for {
		ip, e := m.read("  Iran IPv4 or DNS           > ")
		if e != nil {
			return e
		}
		addr, name, err := iranAddress(context.Background(), ip, net.DefaultResolver.LookupIP)
		if err == nil {
			for {
				raw, e := m.read("  Iran CDN (optional, e.g. cloudflare.example,arvan.example) > ")
				if e != nil {
					return e
				}
				cf, second, err := parseIranCDNs(raw)
				if err != nil || name != "" && (cf == name || second == name) {
					fmt.Println("  Use one or two distinct proxied hostnames, without scheme or port")
					continue
				}
				rawHost, e := m.read("  Kharej CF   (backup)       > ")
				if e != nil {
					return e
				}
				kh, e := normalizeSNI(rawHost)
				if e != nil || kh != "" && (kh == cf || kh == second) {
					fmt.Println("  Use a separate proxied Kharej hostname")
					continue
				}
				return m.createBackup(false, addr, name, raw, kh)
			}
		}
		fmt.Println("  ", err)
	}
}
func createFor(cf bool, iran string) error { return createNamed(cf, iran, "") }
func createNamed(cf bool, iran, name string, origin ...int) error {
	return createWithIranCF(cf, iran, name, "", origin...)
}
func createWithIranCF(cf bool, iran, name, iranCF string, origin ...int) error {
	return (*menuReader)(nil).createBackup(cf, iran, name, iranCF, "", origin...)
}
func (m *menuReader) createBackup(cf bool, iran, name, iranCF, kh string, origin ...int) error {
	host, e := localRoute()
	if e != nil {
		return e
	}
	ip := os.Getenv("REVLINK_PUBLIC_IP")
	if ip == "" {
		ip = host
	}
	parsed, e := netip.ParseAddr(ip)
	if !cf && (e != nil || !goodIP(ip) || parsed.IsPrivate()) {
		return errors.New("NAT or unknown public IP. Set REVLINK_PUBLIC_IP to the server public IPv4 when opening this menu")
	}
	base := 443
	if cf {
		if len(origin) > 0 {
			base = origin[0]
		}
		if !allowedEdge("cf-ws", strconv.Itoa(base)) {
			return errors.New("unsupported HTTPS port")
		}
		host = "127.0.0.1"
		ip = ""
	} else {
		if iran != "" {
			base, e = freshCompact()
		} else {
			base, e = freshBase()
		}
		if e != nil {
			return e
		}
	}
	item, e := newRecord("portal", ip+":"+strconv.Itoa(base))
	if e != nil {
		return e
	}
	if cf {
		item.Endpoint = "Cloudflare:" + strconv.Itoa(base)
	}
	item.Kind = "Kharej"
	item.Transport = "pending"
	folder := filepath.Join(stateRoot, item.Name)
	keys := filepath.Join(folder, "keys")
	if e = os.Mkdir(folder, 0700); e != nil {
		return e
	}
	keep := false
	defer func() {
		if !keep {
			removeCreatedFiles(item.Name)
		}
	}()
	if e = initKeys([]string{"--dir", keys}); e != nil {
		return e
	}
	p := pair{IP: ip, Pin: readText(filepath.Join(keys, "pin.txt")), Token: readText(filepath.Join(keys, "token")), Base: base, Until: time.Now().Add(30 * time.Minute).Unix()}
	if iran != "" {
		if ip == iran {
			return errors.New("Iran and Kharej must differ")
		}
		p.Iran = iran
		p.IranCF, p.IranCDN2, e = parseIranCDNs(iranCF)
		if e != nil {
			return e
		}
		p.Split = true
		p.Compact = true
		p.CDNPair = p.IranCF != ""
		if kh != "" {
			p.FallbackHost = kh
			for _, port := range edgePorts {
				l, err := net.Listen("tcp4", fmt.Sprintf(":%d", port))
				if err == nil {
					l.Close()
					p.FallbackPort = port
					break
				}
			}
			if p.FallbackPort == 0 {
				return errors.New("no available Cloudflare HTTPS port on Kharej")
			}
			fmt.Printf("  Backup pairing %s:%d\n", kh, p.FallbackPort)
		}
	}
	if name != "" {
		if e = os.WriteFile(filepath.Join(folder, "iran-host"), []byte(name), 0600); e != nil {
			return e
		}
		fmt.Println("  DNS only /", name, "->", iran)
	}
	if e = persist(filepath.Join(folder, "pair.json"), p); e != nil {
		return e
	}
	if e = os.WriteFile(filepath.Join(folder, "local-ip"), []byte(host), 0600); e != nil {
		return e
	}
	keep = true
	if e = installUnit(item, []string{"agent", "--dir", folder}); e != nil {
		return e
	}
	showCode(p)
	if m != nil {
		return m.finish18(item.Name + ".service")
	}
	return nil
}
func displayState(r record) record {
	if r.Entry {
		return r
	}
	var s selection
	if json.Unmarshal([]byte(readText(filepath.Join(stateRoot, r.Name, "selected.json"))), &s) == nil {
		r.Transport = direction(s.Reverse) + " " + label(s.Mode)
		if s.Mode == "balance" {
			r.Transport = "Balancer"
		}
		r.Kind = "Kharej " + formatPorts(s.Ports)
	}
	r.Endpoint = "Peer: " + iranPeer(filepath.Join(stateRoot, r.Name), s)
	return r
}
func (m *menuReader) pending() error {
	items, e := records()
	if e != nil {
		return e
	}
	var active []pair
	var labels []string
	for _, r := range items {
		if r.Entry || displayState(r).Transport != "pending" || serviceStatus(r.Name+".service") != "active" {
			continue
		}
		var p pair
		if json.Unmarshal([]byte(readText(filepath.Join(stateRoot, r.Name, "pair.json"))), &p) == nil && p.Until > time.Now().Unix() {
			active = append(active, p)
			labels = append(labels, r.Name)
		}
	}
	if len(active) == 0 {
		return errors.New("no pending Kharej codes")
	}
	i, e := m.choice("Reveal private pairing code", append(labels, "Back")...)
	if e == nil && i <= len(active) {
		showCode(active[i-1])
	}
	return e
}
func printRow(s sample) {
	fmt.Printf("%-8s %-12s %8.2f ms %10.1f %10.1f %9.1f\n", direction(s.Reverse), label(s.Mode), s.RTT, s.Down, s.Up, s.score())
}
func pretty(s sample) string           { return direction(s.Reverse) + " / " + cloudLabel(s) }
func (m *menuReader) joinAgent() error { return m.joinWith(nil) }
func (m *menuReader) joinWith(old *record) error {
	prompt := "  Private RV46 / RV45 / RV42 code: "
	if old == nil {
		layoutTitle("NEW TUNNEL", "Iran")
	} else {
		ports, e := replacementPorts(*old)
		if e != nil {
			return e
		}
		if readPanelRow(*old).state != "active" {
			return errors.New("start this entry first")
		}
		header("Recover tunnel")
		fmt.Println("  Existing service stays up during tests / keep TCP " + formatPorts(ports))
		prompt = "  Fresh private Kharej code (Enter to cancel): "
	}
	input, e := m.read(prompt)
	if e != nil {
		return e
	}
	if old != nil && strings.TrimSpace(input) == "" {
		return nil
	}
	p, e := decodePair(input)
	if e != nil {
		return e
	}
	name, e := m.pairDomain(&p)
	if e != nil {
		return e
	}
	p.domainName = name
	// Scope comes before network I/O: CDN-only must never depend on a direct
	// TCP or ICMP check. A fresh CDN-capable code is required on older peers.
	scope, yes, e := m.chooseProbeScope(p.probes(name))
	if e != nil || !yes {
		return e
	}
	if e = p.beginScope(scope); e != nil {
		return fmt.Errorf("pairing: %w", e)
	}
	chosen, yes, e := p.ranking(m, name, scope)
	if e != nil || !yes {
		return e
	}
	if old != nil {
		return m.applyRoute(*old, p, chosen)
	}
	customerCard(chosen)
	prompt = "  Ports             " + aqua("> ")
	if p.cloud() {
		prompt = fmt.Sprintf("Customer TCP ports (port %d reserved): ", p.Base)
	}
	for {
		raw, e := m.read(prompt)
		if e != nil {
			return e
		}
		ports, e := parsePorts(raw)
		if e != nil || len(ports) == 0 {
			fmt.Println("Enter unique ports 1-65535.")
			continue
		}
		ok := true
		for _, port := range ports {
			if p.reserved(port) || cloudPortConflict(chosen, port) {
				fmt.Println("Reserved for this link:", port)
				ok = false
				break
			}
			l, e := net.Listen("tcp4", fmt.Sprintf("0.0.0.0:%d", port))
			if e != nil {
				fmt.Println(e)
				ok = false
				break
			}
			l.Close()
		}
		if !ok {
			continue
		}
		var unit string
		started := time.Now()
		progress := func(step string) {
			fmt.Printf("  +%5.1fs  %s\n", time.Since(started).Seconds(), step)
		}
		if len(chosen.Picks) > 0 {
			e = installGroupProgress(p, chosen.Picks, ports, progress, &unit)
		} else {
			e = attachProgress(p, selection{Mode: chosen.Mode, SNI: chosen.Name, Edge: chosen.Edge, Ports: ports, Reverse: chosen.Reverse}, chosen.Name, progress, &unit)
		}
		if e != nil {
			return e
		}
		progress("Route verified")
		connectedCard(p, chosen, ports, serviceStatus(unit))
		return m.finish18(unit)
	}
}
func cloudPortConflict(s sample, port int) bool {
	if s.Edge > 0 && s.Edge == port {
		return true
	}
	for _, x := range s.Picks {
		if x.Edge > 0 && x.Edge == port {
			return true
		}
	}
	return false
}
func attach(p pair, s selection, name string, created ...*string) error {
	return attachProgress(p, s, name, func(string) {}, created...)
}
func attachProgress(p pair, s selection, name string, progress func(string), created ...*string) error {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return err
	}
	s.Session = base64.RawURLEncoding.EncodeToString(secret)
	if nativeLink(s.Mode) {
		p.GRE, _, _, _ = greEnds(p.Pin)
	}
	peer := p.addr(s.Mode)
	if s.Edge > 0 {
		peer = net.JoinHostPort(name, strconv.Itoa(s.Edge))
	}
	if s.Reverse {
		peer = reverseEndpoint(p, s.Mode, s.Edge)
	}
	r, e := newRecord("bridge", peer)
	if e != nil {
		return e
	}
	r.Entry = true
	r.Reverse = s.Reverse
	r.Kind = "Iran " + formatPorts(s.Ports)
	r.Transport = direction(s.Reverse) + " " + label(s.Mode)
	if s.Mode == "balance" {
		r.Transport = "Balancer"
	}
	r.Wire = s.Mode
	r.Hostname = name
	root := filepath.Join(stateRoot, r.Name)
	keys := filepath.Join(root, "keys")
	if e = os.Mkdir(root, 0700); e != nil {
		return e
	}
	if s.Reverse {
		if e = initKeys([]string{"--dir", keys, "--sni", name}); e != nil {
			removeCreatedFiles(r.Name)
			return e
		}
		s.Pin = readText(filepath.Join(keys, "pin.txt"))
		s.SNI = name
		s.Session = readText(filepath.Join(keys, "token"))
	} else {
		if e = os.Mkdir(keys, 0700); e != nil {
			removeCreatedFiles(r.Name)
			return e
		}
		for file, v := range map[string]string{"pin.txt": p.Pin, "token": s.Session} {
			if e = os.WriteFile(filepath.Join(keys, file), []byte(v+"\n"), 0600); e != nil {
				removeCreatedFiles(r.Name)
				return e
			}
		}
	}
	args := []string{"direct-client", "--paired", "--dir", keys, "--connect", peer, "--ports", formatPorts(s.Ports), "--transport", s.Mode, "--control", filepath.Join(root, "speed.sock")}
	if name != "" {
		args = append(args, "--sni", name)
	}
	if s.Reverse {
		args = []string{"portal", "--dir", keys, "--link", peer, "--ports", formatPorts(s.Ports), "--bind", "0.0.0.0", "--transport", s.Mode, "--control", filepath.Join(root, "speed.sock")}
		if cloudMode(s.Mode) {
			args = append(args, "--cf-origin", name)
		}
		if s.Mode == "reality" {
			args = append(args, "--reality-sni", name)
		}
	}
	if s.Reverse && !cloudMode(s.Mode) && p.Split {
		args = append(args, "--fw-peer", p.IP, "--fw-pin", p.Pin)
	}
	if e = markPublicPorts(root, s.Ports); e != nil {
		removeCreatedFiles(r.Name)
		return e
	}
	if nativeLink(s.Mode) {
		file := filepath.Join(root, "entry.json")
		if e = persist(file, startData{p.IP, p.Pin, s.Mode, args}); e != nil {
			removeCreatedFiles(r.Name)
			return e
		}
		args = []string{"entry", file}
	}
	if e = p.saveRoute(root, &s); e != nil {
		removeCreatedFiles(r.Name)
		return e
	}
	if len(created) > 0 {
		*created[0] = r.Name + ".service"
	}
	progress("1/3  Starting local service")
	if e = installUnit(r, args); e != nil {
		return e
	}
	progress("2/3  Waiting for Kharej activation")
	if e = p.call(s); e != nil {
		return fmt.Errorf("final activation not confirmed: %w. Check status on both hosts. If Kharej is pending remove only the new Iran entry and retry", e)
	}
	progress("3/3  Checking live route RTT")
	var testErr error
	if s.Reverse {
		_, testErr = socketMeasure(filepath.Join(root, "speed.sock"), s.Mode, 0)
	} else {
		_, testErr = measure(context.Background(), s.Mode, peer, name, p.Pin, secret, 0)
	}
	if testErr != nil {
		return fmt.Errorf("services installed but final RTT check failed: %w", testErr)
	}

	return nil
}
