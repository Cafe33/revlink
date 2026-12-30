package main

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"
)

type sniResult struct {
	host, region string
	s            sample
	err          error
}

func sniTime(ms float64) string {
	if ms < 0.01 {
		return "<0.01"
	}
	return fmt.Sprintf("%.2f", ms)
}
func sniLabel(n string) string {
	if n == "" {
		return "No SNI"
	}
	return n
}
func sortSNI(a []sniResult, speed bool) {
	sort.SliceStable(a, func(i, j int) bool {
		x, y := a[i], a[j]
		if x.err != nil {
			return false
		}
		if y.err != nil {
			return true
		}
		if speed {
			return x.s.score() > y.s.score()
		}
		return x.s.RTT+x.s.Jitter < y.s.RTT+y.s.Jitter
	})
}
func sniTitle(r record, local bool) {
	if local {
		if tty {
			fmt.Print("\033[2J\033[H")
		}
		fmt.Println(aqua("  REVLINK   /   SNI LAB") + gold("                     LOCAL  /  127.0.0.1"))
		line()
	} else {
		header("SNI settings")
	}
	fmt.Printf("  %-23s   Current   %s\n", direction(r.Reverse)+" / "+label(r.Wire), aqua(sniLabel(r.Hostname)))
	if local {
		fmt.Println(muted("  Real loopback measurements   /   No external traffic or service edits"))
	}
	line()
}
func sniTable(r record, rows []sniResult, fast, local bool) {
	sniTitle(r, local)
	fmt.Println(muted("  ID   REGION    TLS NAME                   RTT    JITTER    DOWN      UP"))
	fmt.Println(muted("                                            ms        ms    Mbps    Mbps"))
	for i, x := range rows {
		prefix := fmt.Sprintf("  %-4d %-9s %-23s", i+1, x.region, sniLabel(x.host))
		if x.err != nil {
			fmt.Println(muted(prefix + "   unavailable"))
			continue
		}
		str := fmt.Sprintf("%s %7s %8.2f", prefix, sniTime(x.s.RTT), x.s.Jitter)
		if fast {
			str += fmt.Sprintf(" %8.1f %7.1f", x.s.Down, x.s.Up)
		} else {
			str += "        -       -"
		}
		if i == 0 {
			str = lime(str)
		}
		fmt.Println(str)
	}
	line()
	metric := "RTT + jitter"
	if fast {
		metric = "download, upload and latency"
	}
	fmt.Println(gold("  BEST  ") + lime(sniLabel(rows[0].host)) + muted("   /   "+metric))
	if local {
		fmt.Println(gold("  Local ranking only. Repeat on the real link before selecting."))
	}
}
func (m *menuReader) sniMenu(r record, local bool, replacement ...*string) error {
	orig := r
	if !r.Entry {
		return errors.New("select an Iran tunnel")
	}
	var members []sample
	idx := 0
	if r.Wire == "balance" {
		var err error
		members, err = sniMembers(filepath.Join(stateRoot, r.Name))
		if err != nil {
			return err
		}
		var choices []string
		for _, x := range members {
			choices = append(choices, pretty(x)+" / "+sniLabel(x.Name))
		}
		n, err := m.choice("Choose balancer member", append(choices, "Back")...)
		if err != nil || n > len(members) {
			return err
		}
		idx = n - 1
		x := members[idx]
		r.Wire = x.Mode
		r.Reverse = x.Reverse
		r.Hostname = x.Name
	}
	if !validMode(r.Wire) {
		return errors.New("unknown transport")
	}
	sniTitle(r, local)
	if cloudMode(r.Wire) {
		fmt.Println("  Cloudflare requires the paired hostname. Re-pair to change domain.")
		a, e := m.read("  [v] Active tunnel speed  [0] Back > ")
		if e == nil && a == "v" {
			return m.speedFor(orig)
		}
		return e
	}
	fmt.Println(muted("  RTT + jitter + download + upload / 32 streams / up to 512 MiB per name on the paired link."))
	fmt.Println("  " + panelKey("1", "Check SNI + speed") + "      Iran + Global")
	fmt.Println("  " + panelKey("2", "Custom name") + "    Test only this hostname")
	if r.Wire != "reality" {
		fmt.Println("  " + panelKey("3", "Disable SNI") + "    Confirm before switching")
	} else {
		fmt.Println("  REALITY requires SNI")
	}
	fmt.Println("  " + panelKey("0", "Back"))
	auto := local && len(os.Args) > 2 && os.Args[2] == "sni-live"
	op := "1"
	var e error
	if !auto {
		op, e = m.read("  > ")
	}
	if e != nil || op == "0" || op == "" {
		return e
	}
	if op != "1" && op != "2" && op != "3" {
		return errors.New("choose 0-3")
	}
	rows := []sniResult{{region: "Baseline"}}
	if r.Wire == "reality" {
		if op == "3" {
			return errors.New("SNI required")
		}
		rows = nil
	}
	add := func(h, region string) {
		for _, x := range rows {
			if x.host == h {
				return
			}
		}
		rows = append(rows, sniResult{host: h, region: region})
	}
	if op != "3" {
		for _, h := range iranNames {
			add(h, "Iran")
		}
		for _, h := range foreignNames {
			add(h, "Global")
		}
		if r.Hostname != "" {
			add(r.Hostname, "Current")
		}
		if op == "2" {
			raw, err := m.read("  DNS hostname > ")
			if err != nil || raw == "" {
				return err
			}
			host, err := normalizeSNI(raw)
			if err != nil {
				return err
			}
			if host == "" {
				return errors.New("invalid SNI")
			}
			rows = []sniResult{{host: host, region: "Custom"}}
		}
	} else if r.Hostname == "" {
		return errors.New("SNI already off")
	}
	root, e := os.MkdirTemp("", "rv-sni-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(root)
	keys := filepath.Join(root, "keys")
	old := log.Writer()
	log.SetOutput(io.Discard)
	defer log.SetOutput(old)
	if e = initKeys([]string{"--dir", keys}); e != nil {
		return e
	}
	var p pair
	var test func(string, byte) (sample, error)
	if local {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		ready := make(chan struct{})
		base, err := freshBase()
		if err != nil {
			cancel()
			return err
		}
		addr := "127.0.0.1:" + strconv.Itoa(base)
		go func() {
			done <- servePrepared(ctx, []string{"--link", addr, "--transport", "https", "--dir", keys, "--ports", "1", "--probe-only"}, ready)
		}()
		select {
		case <-ready:
		case err := <-done:
			cancel()
			return err
		case <-time.After(4 * time.Second):
			cancel()
			return errors.New("local startup timeout")
		}
		defer func() {
			cancel()
			select {
			case <-done:
			case <-time.After(time.Second):
			}
		}()
		key, err := loadToken(filepath.Join(keys, "token"))
		if err != nil {
			return err
		}
		pin := readText(filepath.Join(keys, "pin.txt"))
		test = func(name string, t byte) (sample, error) { return measure(ctx, "https", addr, name, pin, key, t) }
	} else {
		unlock, err := testLock()
		if err != nil {
			return err
		}
		defer unlock()
		if members != nil && !r.Reverse && dynamicName(r.Wire) {
			entry, err := savedDirectMember(filepath.Join(stateRoot, orig.Name), idx, r.Wire)
			if err != nil {
				return err
			}
			entry, err = resolveMember(filepath.Join(stateRoot, orig.Name), entry)
			if err != nil {
				return err
			}
			fmt.Println("  Verified member /", memberFlag(entry, "--connect"))
			test = func(name string, t byte) (sample, error) {
				return measureSavedMember(context.Background(), entry, name, t)
			}
		} else {
			p, e = storedRoute(filepath.Join(stateRoot, r.Name))
			if e != nil {
				return e
			}
			if e = p.renewRouteWithCallback(r.Reverse); e != nil {
				return e
			}
			defer p.call(selection{Mode: "pause"})
			test = func(name string, t byte) (sample, error) {
				return testSNI(p, r.Wire, name, root, r.Reverse, t)
			}
		}
	}
	speed := true
	for {
		sniTitle(r, local)
		fmt.Println(muted("  TEST   TLS NAME                     RTT    JITTER     DOWN       UP"))
		fmt.Println(muted("                                       ms        ms     Mbps     Mbps"))
		for i := range rows {
			x := &rows[i]
			prefix := fmt.Sprintf("  %2d/%-2d  %-23s", i+1, len(rows), sniLabel(x.host))
			if tty {
				fmt.Print(prefix + "  testing ...\r")
			}
			x.s, x.err = test(x.host, 71)
			x.s.Name = x.host
			if x.err != nil {
				fmt.Println(muted(prefix + "  unavailable"))
				continue
			}
			fmt.Printf("%s %8s %8.2f %8.1f %8.1f\n", prefix, sniTime(x.s.RTT), x.s.Jitter, x.s.Down, x.s.Up)
		}
		line()
		sortSNI(rows, speed)
		if rows[0].err != nil {
			return fmt.Errorf("no successful probes: %w", rows[0].err)
		}
		sniTable(r, rows, speed, local)
		if op != "3" {
			fmt.Println("  " + panelKey("v", "Retest") + "   32 streams / up to 512 MiB per row")
		}
		a, err := m.read("  [ID] Review    [0] Back    > ")
		if err != nil || a == "" || a == "0" {
			return err
		}
		if a == "v" && op != "3" {
			speed = true
			continue
		}
		i, err := strconv.Atoi(a)
		if err != nil || i < 1 || i > len(rows) {
			return errors.New("invalid ID")
		}
		pick := rows[i-1]
		if pick.err != nil {
			return pick.err
		}
		if local {
			fmt.Println("  Preview only  /  " + aqua(sniLabel(pick.host)) + "  /  No changes saved")
			_, err = m.read("  Enter to return ")
			return err
		}
		if pick.host == r.Hostname {
			return errors.New("unchanged")
		}
		fmt.Println("  New SNI   " + aqua(sniLabel(pick.host)))
		if members != nil {
			fmt.Printf("  Member %d / %s / %s only\n", idx+1, direction(r.Reverse), label(r.Wire))
			if !r.Reverse && dynamicName(r.Wire) {
				a, err := m.read("  [1] Apply to this member only / new connections   [0] Cancel > ")
				if err != nil || a != "1" {
					return err
				}
				return requestMemberName(filepath.Join(stateRoot, orig.Name, fmt.Sprintf("k%d", idx)), r.Wire, pick.host)
			}
			fmt.Printf("  Only member %d changes SNI. Coordinated update reconnects the balancer.\n", idx+1)
			members[idx].Name = pick.host
			return m.applyRoute(orig, p, sample{Picks: members}, replacement...)
		}
		return m.applyRoute(orig, p, pick.s, replacement...)
	}
}

func testSNI(p pair, mode, name, root string, rev bool, t byte) (sample, error) {
	defer p.call(selection{Mode: "pause"})
	if nativeLink(mode) {
		p.GRE, _, _, _ = greEnds(p.Pin)
	}
	q := p
	if t == 4 {
		q.profile = "Quick"
	} else {
		q.profile = "Full"
	}
	if rev {
		return q.reverseTest(context.Background(), mode, name, root, t)
	}
	if err := q.call(selection{Mode: mode, SNI: name}); err != nil {
		return sample{}, err
	}
	key, err := base64.RawURLEncoding.DecodeString(q.Token)
	if err != nil {
		return sample{}, err
	}
	return measure(context.Background(), mode, q.addr(mode), name, q.Pin, key, t)
}
func sniMembers(root string) ([]sample, error) {
	var cfg groupConfig
	bad := errors.New("cannot safely read group members")
	if json.Unmarshal([]byte(readText(filepath.Join(root, "routes.json"))), &cfg) != nil || len(cfg.Entries) == 0 {
		return nil, bad
	}
	var out []sample
	for i, x := range cfg.Entries {
		if len(x.Args) < 2 || !validMode(x.Mode) || (x.Args[0] != "portal" && x.Args[0] != "direct-client") {
			return nil, bad
		}
		z := sample{Mode: x.Mode, Reverse: x.Args[0] == "portal"}
		for j, a := range x.Args[:len(x.Args)-1] {
			v := x.Args[j+1]
			switch a {
			case "--sni", "--cf-origin", "--reality-sni":
				z.Name = v
			case "--link", "--connect":
				if cloudMode(x.Mode) {
					_, port, e := net.SplitHostPort(v)
					if e != nil {
						return nil, bad
					}
					z.Edge, _ = strconv.Atoi(port)
				}
			}
		}
		if cloudMode(x.Mode) && (z.Edge == 0 || z.Name == "") {
			return nil, bad
		}
		if z.Reverse && z.Name == "" {
			b, _ := pem.Decode([]byte(readText(filepath.Join(root, fmt.Sprintf("k%d", i), "cert.pem"))))
			if b == nil {
				return nil, bad
			}
			c, e := x509.ParseCertificate(b.Bytes)
			if e != nil {
				return nil, e
			}
			if len(c.DNSNames) > 0 {
				z.Name = c.DNSNames[0]
			}
		}
		out = append(out, z)
	}
	return out, nil
}
