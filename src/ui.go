package main

import (
	"bufio"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

var demo bool
var tty = func() bool {
	fi, e := os.Stdout.Stat()
	return e == nil && fi.Mode()&os.ModeCharDevice != 0 && os.Getenv("TERM") != "dumb" && os.Getenv("REVLINK_PLAIN") != "1"
}()

func paint(code, s string) string {
	if !tty || os.Getenv("NO_COLOR") != "" {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}
func aqua(s string) string  { return paint("1;96", s) }
func muted(s string) string { return paint("90", s) }
func lime(s string) string  { return paint("1;92", s) }
func gold(s string) string  { return paint("1;93", s) }
func line()                 { fmt.Println(muted("  " + strings.Repeat("─", 72))) }
func header(name string) {
	if tty {
		fmt.Print("\x1b[2J\x1b[H")
	}
	badge := aqua("  TUNNEL MANAGER")
	if demo {
		badge = gold("  DEMO  /  SIMULATED DATA")
	}
	fmt.Println("  " + paint("1;30;106", "  R  ") + aqua("  REVLINK ") + muted("4.6.2-exp7 /   ") + paint("1;97", fmt.Sprintf("%-22s", name)) + badge)
	line()
}
func menuTitle(title string, items []string) {
	if strings.HasPrefix(title, "RevLink v") {
		title = "Dashboard"
		header(title)
		fmt.Println("  " + muted("MANAGE") + "                         " + muted("TOOLS"))
		for _, p := range [][2]int{{1, 4}, {2, 8}, {3, 5}, {7, 6}} {
			fmt.Printf("\n  %s  %-23s   %s  %s\n", aqua(fmt.Sprintf("[%d]", p[0])), items[p[0]-1], aqua(fmt.Sprintf("[%d]", p[1])), items[p[1]-1])
		}
		if len(items) > 8 {
			fmt.Printf("\n  %s  %s\n", aqua("[9]"), items[8])
			if len(items) > 9 {
				fmt.Printf("  %s %s\n", aqua("[10]"), items[9])
			}
		}
		fmt.Println()
		line()
		return
	}
	if title == "Preview / Connection" || title == "This server" || title == "Kharej / Connection" {
		header(title)
	} else {
		fmt.Println("\n  " + aqua(title))
	}
	for i, v := range items {
		fmt.Printf("\n  %s  %s\n", aqua(fmt.Sprintf("[%d]", i+1)), v)
	}
	fmt.Println()
}

type probe struct {
	m   string
	rev bool
}

func plan(cloud bool, name string) []probe {
	if cloud {
		return []probe{{"cf-ws", false}, {"cf-grpc", false}}
	}
	var a []probe
	for _, rev := range []bool{false, true} {
		for _, m := range append(append([]string{}, modes...), "bound", "gre", "ipip") {
			if m != "reality" || name != "" {
				a = append(a, probe{m, rev})
			}
		}
	}
	return a
}

type screen struct {
	p      pair
	todo   []probe
	got    map[probe]sample
	failed map[probe]string
	info   string
}

func (s screen) draw(n int, rank []sample) {
	a := len(s.todo)
	title := "Link benchmark"
	if rank != nil {
		title = "Choose a route"
	}
	header(title)
	route := "Direct + Reverse"
	if s.p.cloud() {
		route = fmt.Sprintf("Cloudflare  /  TLS %d", s.p.Base)
	}
	fmt.Printf("  %s   %s\n", aqua(route), muted(s.p.IP))
	pos := n * 28 / a
	current := "Finished"
	if n < a {
		v := s.todo[n]
		current = direction(v.rev) + " / " + label(v.m)
	}
	fmt.Printf("  %s%s  %2d/%d   %s\n", aqua(strings.Repeat("━", pos)), muted(strings.Repeat("─", 28-pos)), n, a, current)
	line()
	if s.p.cloud() {
		fmt.Println(aqua("  CLOUDFLARE    ") + muted("  ID     RTT ms      DOWN Mbps    UP Mbps    STATUS"))
	} else {
		fmt.Println("  " + muted("PROTOCOL") + "       " + aqua("DIRECT") + "                       " + paint("1;95", "REVERSE"))
		fmt.Println(muted("                 ID  RTT    DOWN      UP      ID  RTT    DOWN      UP"))
	}
	ids := map[probe]int{}
	for i, r := range rank {
		ids[r.asProbe()] = i + 1
	}
	cell := func(v probe) string {
		if r, ok := s.got[v]; ok {
			id := "  "
			if i := ids[v]; i > 0 {
				id = fmt.Sprintf("%2d", i)
			}
			val := fmt.Sprintf("%2s %5.1f %7.1f %7.1f    ", id, r.RTT, r.Down, r.Up)
			if ids[v] == 1 {
				return lime(val)
			}
			return val
		}
		if _, bad := s.failed[v]; bad {
			return gold(fmt.Sprintf("%-29s", "   unavailable"))
		}
		if n < a && s.todo[n] == v {
			return aqua(fmt.Sprintf("%-29s", "   testing ..."))
		}
		if s.p.cloud() && v.rev {
			return muted(fmt.Sprintf("%-29s", "   n/a"))
		}
		return muted(fmt.Sprintf("%-29s", "   -"))
	}
	for _, v := range s.todo {
		if v.rev {
			break
		}
		if s.p.cloud() {
			title := "WebSocket TLS"
			if v.m == "cf-grpc" {
				title = "gRPC / H2"
			}
			if r, ok := s.got[v]; ok {
				id := "--"
				if ids[v] > 0 {
					id = fmt.Sprintf("%02d", ids[v])
				}
				fmt.Printf("  %-16s%s   %8.1f     %10.1f %10.1f    %s\n", title, aqua(id), r.RTT, r.Down, r.Up, lime("READY"))
			} else {
				fmt.Printf("  %-16s%s\n", title, cell(v))
			}
			continue
		}
		fmt.Printf("  %-15s%s%s\n", label(v.m), cell(v), cell(probe{v.m, true}))
	}
	line()
	fmt.Printf("  %s    %s    %s\n", muted("RTT ms  /  Mbps"), lime(fmt.Sprintf("%d passed", len(s.got))), gold(fmt.Sprintf("%d failed", len(s.failed))))
	if rank != nil && s.p.cloud() {
		for _, v := range s.todo {
			if msg := s.failed[v]; msg != "" {
				fmt.Println("  " + label(v.m) + " " + strconv.QuoteToASCII(msg))
			}
		}
	}
	if len(rank) > 0 {
		fmt.Printf("  %s  %s   %s\n", lime("BEST  01"), pretty(rank[0]), muted(fmt.Sprintf("score %.1f", rank[0].score())))
	}
}
func (s screen) run(test func(probe) (sample, error)) []sample {
	var ok []sample
	for i, v := range s.todo {
		if tty {
			s.draw(i, nil)
		} else {
			fmt.Printf("  %-8s %-15s ", direction(v.rev), label(v.m))
		}
		r, e := test(v)
		if e != nil || r.score() <= 0 {
			reason := "no throughput"
			if e != nil {
				reason = e.Error()
			}
			s.failed[v] = reason
			if !tty {
				fmt.Println("failed", reason)
			}
		} else {
			s.got[v] = r
			ok = append(ok, r)
			if !tty {
				fmt.Printf("%.1f ms   %.1f / %.1f Mbps\n", r.RTT, r.Down, r.Up)
			}
		}
	}
	sort.SliceStable(ok, func(i, j int) bool { return ok[i].score() > ok[j].score() })
	if ok == nil {
		ok = []sample{}
	}
	s.draw(len(s.todo), ok)
	return ok
}
func (m *menuReader) pick(s screen, ok []sample) (sample, bool, error) {
	for {
		raw, e := m.read("  " + aqua("Route ID") + "  /  D details  /  0 back   > ")
		if e != nil {
			return sample{}, false, e
		}
		if strings.EqualFold(raw, "d") {
			header("Diagnostics")
			fmt.Println(s.info)
			for _, v := range s.todo {
				if reason, bad := s.failed[v]; bad {
					fmt.Printf("  %s  %s   %s\n", direction(v.rev), label(v.m), strconv.QuoteToASCII(reason))
				}
			}
			if len(s.failed) == 0 {
				fmt.Println("  All tested routes responded.")
			}
			_, e = m.read("  Enter to return ")
			if e != nil {
				return sample{}, false, e
			}
			s.draw(len(s.todo), ok)
			continue
		}
		i, e := strconv.Atoi(raw)
		if e == nil && i == 0 {
			return sample{}, false, nil
		}
		if e == nil && i > 0 && i <= len(ok) {
			return ok[i-1], true, nil
		}
		fmt.Println("  Select a successful ID from the table.")
	}
}
func (p pair) benchUI(m *menuReader, name string) (sample, bool, error) {
	s := screen{p, plan(p.cloud(), name), map[probe]sample{}, map[probe]string{}, ""}
	header("Preparing checks")
	if p.cloud() {
		fmt.Println("  WSS and gRPC on 443   /   up to 512 MiB + overhead")
	} else {
		fmt.Printf("  Up to 6.5 GiB + overhead   /   Reverse port %d\n", p.Base+1)
	}
	if demo {
		i := 0
		ok := s.run(func(v probe) (sample, error) {
			if p.cloud() {
				time.Sleep(900 * time.Millisecond)
			} else {
				time.Sleep(270 * time.Millisecond)
			}
			i++
			if v.m == "ipip" && v.rev {
				return sample{}, fmt.Errorf("demo: protocol 4 unavailable")
			}
			down, up := float64(1180-(i*93)%840), float64(620-(i*41)%360)
			if isKCP(v.m) {
				down = 13
				up = 10
			}
			return sample{Mode: v.m, Reverse: v.rev, Down: down, Up: up, RTT: 36 + float64(i%8)*1.3}, nil
		})
		return m.pick(s, ok)
	}
	old := log.Writer()
	log.SetOutput(io.Discard)
	defer log.SetOutput(old)
	root, e := os.MkdirTemp("", "rv43-")
	if e != nil {
		return sample{}, false, e
	}
	defer os.RemoveAll(root)
	if !p.cloud() {
		fmt.Println("  Checking latency ...")
		s.info = "  Iran -> Kharej  " + icmpReport(p.IP)
		if e = p.call(selection{Mode: "icmp-ping"}); e != nil {
			s.info += "\n  Peer ICMP unavailable"
		}
		if e = initKeys([]string{"--dir", filepath.Join(root, "keys"), "--sni", name}); e != nil {
			return sample{}, false, e
		}
	}
	wasRev := false
	ok := s.run(func(v probe) (sample, error) {
		if v.rev && !wasRev {
			wasRev = true
			p.call(selection{Mode: "pause"})
		}
		return p.testDirection(v.m, name, root, v.rev)
	})
	p.call(selection{Mode: "pause"})
	return m.pick(s, ok)
}
func preview() error {
	demo = true
	m := &menuReader{input: bufio.NewScanner(os.Stdin)}
	for {
		i, e := m.choice("RevLink v4.6.2-exp7", "New tunnel", "Pairing information", "Tunnel status", "Speed test", "Remove tunnel", "Remove all", "Exit", "ICMP diagnostics", "Toggle local ping [demo]", "Live health")
		if e != nil || i == 7 {
			return nil
		}
		if i != 1 && i != 4 {
			fmt.Println("  Preview only. Use 1 or 4. No services are changed.")
			m.read("  Enter ")
			continue
		}
		role, e := m.choice("This server", "Kharej - generate code", "Iran - paste code", "Back")
		if e != nil {
			return nil
		}
		if role == 3 {
			continue
		}
		if role == 1 {
			m.read("  Iran public IPv4 or DNS name: ")
			fmt.Println("  DEMO code only / PREVIEW.RV45")
			m.read("  Enter ")
			continue
		}
		m.read("  Private RV45 code: ")
		name, e := m.read("  CDN domain (arvan.example for local Arvan demo): ")
		if e != nil {
			return nil
		}
		todo := plan(false, "auto")
		arvanDemo := strings.EqualFold(name, "arvan.example")
		if name != "" {
			todo = append(todo, probe{"cf-ws", true}, probe{"cf-grpc", true})
		}
		scope, yes, e := m.chooseProbeScope(todo)
		if e != nil {
			return nil
		}
		if !yes {
			continue
		}
		todo = scope.filter(todo)
		if arvanDemo {
			samplePair := pair{IranCF: name}
			todo, _ = samplePair.filterArvan(todo, "", func(host string) bool {
				return host == name && isArvanAddresses([]string{"185.143.233.235", "185.143.234.235"})
			})
		}
		idx := 0
		rows, _ := liveRanking(todo, func(x probe, prev *sample) (sample, error) {
			idx++
			time.Sleep(50 * time.Millisecond)
			a := sample{Mode: x.m, Reverse: x.rev, Down: float64(1450 - idx*22), Up: float64(610 - idx*9), RTT: float64(32 + idx%11), Jitter: float64(idx % 5)}
			if x.m == "reality" {
				a.Name = foreignNames[0]
				if x.rev {
					a.Name = iranNames[0]
				}
			}
			if x.m == "cf-ws" {
				a.Name = name
				if arvanDemo {
					return testCloudPortsOn(arvanPortOrder(edgePorts), x.m, prev, x.rev, 4, func(port int, ticks byte) (sample, error) {
						if port != 2096 {
							return sample{}, fmt.Errorf("demo unavailable")
						}
						return a, nil
					})
				}
				a.Edge = 8443
			}
			if x.m == "cf-grpc" {
				a.Edge = 443
			}
			return a, nil
		})
		v, yes, e := m.chooseRank(rows, groupOptions(rows), nil, false)
		if len(v.Picks) > 0 {
			v.Mode = "balance"
		}
		if e != nil {
			return nil
		}
		if !yes {
			continue
		}
		ports, e := m.read("  TCP ports [6001,6002]  > ")
		if e != nil {
			return nil
		}
		if ports == "" {
			ports = "6001,6002"
		}
		if _, e = parsePorts(ports); e != nil {
			fmt.Println(e)
		} else {
			fmt.Println("  " + lime("PREVIEW") + "  " + pretty(v) + "  /  " + ports + "   No changes made.")
		}
		m.read("  Enter to return ")
	}
}
