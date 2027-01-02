package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

var edgePorts = []int{443, 8443, 2053, 2083, 2087, 2096}

func allowedEdge(mode, port string) bool {
	if !cloudMode(mode) {
		return false
	}
	for _, v := range edgePorts {
		if port == strconv.Itoa(v) {
			return true
		}
	}
	return false
}
func (p pair) launchEdge(ctx context.Context, s selection, root, host string) (*live, error) {
	if p.cloud() || s.Reverse || !allowedEdge(s.Mode, strconv.Itoa(s.Edge)) {
		return nil, errors.New("invalid edge route")
	}
	n, e := domain(s.SNI)
	if e != nil {
		return nil, e
	}
	for _, customer := range s.Ports {
		if customer == s.Edge {
			return nil, errors.New("Cloudflare origin conflicts with customer port")
		}
	}
	if h, ok := ctx.Value(fallbackKey{}).(*edgeHub); ok && s.Edge == h.control.port {
		if !h.allowed(n) {
			return nil, errors.New("origin hostname mismatch")
		}
		p.IP = n
		p.Base = s.Edge
		return p.runChosen(context.WithValue(ctx, cfKey{}, h), s, root, host)
	}
	ln, e := net.Listen("tcp4", "0.0.0.0:"+strconv.Itoa(s.Edge))
	if e != nil {
		return nil, e
	}
	return p.serveHTTPS(ctx, s, root, host, n, edgeOnly{ln})
}
func (p pair) serveHTTPS(ctx context.Context, s selection, root, host, n string, ln net.Listener) (*live, error) {
	h := newHub(n)
	h.control.port = s.Edge
	h.control.Close()
	ctx, cancel := context.WithCancel(context.WithValue(ctx, cfKey{}, h))
	srv := &http.Server{Handler: h, HTTP2: h2Settings(), TLSConfig: h.originTLS(), ReadHeaderTimeout: 6 * time.Second, IdleTimeout: 90 * time.Second}
	p.IP = n
	p.Base = s.Edge
	s.SNI = n
	inner, e := p.runChosen(ctx, s, root, host)
	if e != nil {
		cancel()
		ln.Close()
		return nil, e
	}
	release := permitCloud(ctx, s.Edge)
	go func() {
		if e := srv.ServeTLS(ln, "", ""); e != nil && !errors.Is(e, http.ErrServerClosed) {
			log.Println(e)
			cancel()
		}
	}()
	l := &live{cancel, make(chan error, 1)}
	go func() {
		err := <-inner.done
		inner.stop()
		cancel()
		srv.Close()
		ln.Close()
		release()
		l.done <- err
	}()
	return l, nil
}
func freshBlock() (int, error) {
	for range 64 {
		b, e := freshBase()
		if e != nil {
			return 0, e
		}
		if b > 65523 {
			continue
		}
		ok := true
		for _, n := range []int{b + 5, b + 9} {
			l, e := net.Listen("tcp4", ":"+strconv.Itoa(n))
			if e != nil {
				ok = false
				break
			}
			l.Close()
		}
		if ok {
			return b, nil
		}
	}
	return 0, errors.New("no available five-digit port block")
}

var foreignNames = []string{"play.google.com", "www.microsoft.com", "www.apple.com", "www.cloudflare.com"}
var iranNames = []string{"www.digikala.com", "myket.ir", "divar.ir", "www.aparat.com"}

func (p pair) candidate(v probe, domainName, root string, prior *sample) (sample, error) {
	return p.candidateCtx(context.Background(), v, domainName, root, prior, edgePorts)
}
func (p pair) candidateCtx(ctx context.Context, v probe, domainName, root string, prior *sample, ports []int) (sample, error) {
	iranHost := p.IranCF
	second := v.m != v.transport()
	if second {
		if !v.rev || p.IranCDN2 == "" || p.cloud() {
			return sample{}, errors.New("missing Iran CDN 2")
		}
		iranHost = p.IranCDN2
		v.m = v.transport()
	}
	if !p.light && p.profile != "Guard" {
		if p.profile == "Auto" && prior == nil {
			p.profile = "screen"
		} else if p.profile == "Quick" {
			p.profile = "16quick"
		} else {
			p.profile = "16full"
		}
	}
	if p.ctrl != 0 && nativeLink(v.m) {
		_, _, dev, _ := greEnds(p.Pin)
		if _, err := net.InterfaceByName(dev); err == nil {
			return sample{}, errors.New("native interface already in use, preserved during retest")
		}
	}
	if p.cloud() {
		s, e := p.testDirectionCtx(ctx, v.m, domainName, root, false)
		s.Name = domainName
		return s, e
	}
	if cloudMode(v.m) && v.rev {
		arvanWSS := !p.cdnFast && v.m == "cf-ws" && isArvanHostname(ctx, iranHost)
		attempt := func(cx context.Context, port int, ticks byte) (sample, error) {
			if cx.Err() != nil {
				return sample{}, cx.Err()
			}
			r, e := p.reverseTest(cx, v.m, iranHost, root, ticks, port)
			r.Name = iranHost
			r.cdn2 = second
			return r, e
		}
		if p.cdnFast {
			preferred := 0
			if p.cdnControl.Host == iranHost {
				preferred = p.cdnControl.Port
			}
			return firstWorkingCDNPort(ctx, ports, preferred, v.m, true, prior, p.ticks(20), attempt)
		}
		if arvanWSS {
			return testArvanReversePorts(ctx, ports, prior, p.ticks(20), attempt)
		}
		return testCloudPortsOn(ports, v.m, prior, true, p.ticks(20), func(port int, ticks byte) (sample, error) { return attempt(ctx, port, ticks) })
	}
	if cloudMode(v.m) {
		if _, err := liveEdges(ctx, domainName); err != nil {
			return sample{}, err
		}
		key, err := base64.RawURLEncoding.DecodeString(p.Token)
		if err != nil {
			return sample{}, err
		}
		arvanWSS := !p.cdnFast && v.m == "cf-ws" && isArvanHostname(ctx, domainName)
		if arvanWSS {
			ports = arvanPortOrder(ports)
		}
		attempt := func(cx context.Context, port int, ticks byte) (sample, error) {
			if cx.Err() != nil {
				return sample{}, cx.Err()
			}
			if !arvanWSS && !p.cdnFast {
				if tty {
					fmt.Printf("\r  %s / testing origin %d   ", label(v.m), port)
				} else {
					fmt.Printf("[%d] ", port)
				}
			}
			if err := p.callCtx(cx, selection{Mode: v.m, SNI: domainName, Edge: port}); err != nil {
				return sample{}, err
			}
			defer func() {
				clean, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_ = p.callCtx(clean, selection{Mode: "pause"})
			}()
			r, err := measure(cx, v.m, net.JoinHostPort(domainName, strconv.Itoa(port)), domainName, p.Pin, key, ticks)
			r.Name = domainName
			return r, err
		}
		if p.cdnFast {
			return firstWorkingCDNPort(ctx, ports, 0, v.m, false, prior, p.ticks(20), attempt)
		}
		return testCloudPortsOn(ports, v.m, prior, false, p.ticks(20), func(port int, ticks byte) (sample, error) {
			return attempt(ctx, port, ticks)
		})
	}
	if v.m != "reality" {
		return p.testDirectionCtx(ctx, v.m, "", root, v.rev)
	}
	names := foreignNames
	if v.rev {
		names = iranNames
	}
	ticks := byte(10)
	if prior != nil {
		names = []string{prior.Name}
		ticks = 20
	}
	ticks = p.ticks(ticks)
	if v.m == "ssh22" {
		ticks = 71
		if p.profile == "Full" {
			ticks = 72
		}
		names = []string{""}
	}
	var best sample
	var faults []error
	for _, name := range names {
		if ctx.Err() != nil {
			return sample{}, ctx.Err()
		}
		var s sample
		var e error
		if v.rev {
			s, e = p.reverseTest(ctx, v.m, name, root, ticks)
		} else {
			if e = p.call(selection{Mode: v.m, SNI: name}); e == nil {
				key, _ := base64.RawURLEncoding.DecodeString(p.Token)
				s, e = measure(ctx, v.m, p.addr(v.m), name, p.Pin, key, ticks)
			}
		}
		if e != nil {
			faults = append(faults, fmt.Errorf("%s: %w", name, e))
			continue
		}
		if s.score() > best.score() {
			best = s
			best.Name = name
		}
	}
	if best.score() == 0 {
		return best, fmt.Errorf("no REALITY result: %v", errors.Join(faults...))
	}
	return best, nil
}
func orderRows(a []sample) {
	sort.SliceStable(a, func(i, j int) bool { return a[i].score() > a[j].score() })
}
func rankedTwice(todo []probe, test func(probe, *sample) (sample, error), progress func(int, int, string)) ([]sample, []string) {
	var rows []sample
	var notes []string
	for i, v := range todo {
		progress(i, len(todo)+3, direction(v.rev)+" / "+label(v.m))
		r, e := test(v, nil)
		if e == errFinish {
			orderRows(rows)
			return rows, notes
		}
		if e != nil || r.score() <= 0 {
			notes = append(notes, fmt.Sprintf("%s %s: %v", direction(v.rev), label(v.m), e))
			continue
		}
		notes = append(notes, r.detail("First"))
		rows = append(rows, r)
	}
	orderRows(rows)
	k := min(3, len(rows))
	final := append([]sample{}, rows[k:]...)
	for i, x := range rows[:k] {
		progress(len(todo)+i, len(todo)+k, "Retest / "+pretty(x))
		y, e := test(x.asProbe(), &x)
		if e == errFinish {
			final = append(final, rows[i:k]...)
			break
		}
		if e != nil || y.score() <= 0 {
			final = append(final, x)
			notes = append(notes, fmt.Sprintf("Retest failed %s: %v", pretty(x), e))
			continue
		}
		notes = append(notes, y.detail("Retest"))
		notes = append(notes, fmt.Sprintf("%s  score %.1f -> %.1f", pretty(x), x.score(), y.score()))
		if y.parallel != nil {
			x.parallel = y.parallel
			x.Down, x.Up = y.Down, y.Up
			x.RTT = y.RTT
			x.Jitter = y.Jitter
			final = append(final, x)
			continue
		}
		x.Down = (x.Down + y.Down) / 2
		x.Up = (x.Up + y.Up) / 2
		x.RTT = (x.RTT + y.RTT) / 2
		x.Jitter = (x.Jitter + y.Jitter) / 2
		final = append(final, x)
	}
	orderRows(final)
	return final, notes
}

// Rank eligible ports with short probes, then measure the selected port at full load.
const cloudScoutTicks byte = 4

func testCloudPorts(mode string, prior *sample, reverse bool, ticks byte, try func(int, byte) (sample, error)) (sample, error) {
	return testCloudPortsOn(edgePorts, mode, prior, reverse, ticks, try)
}
func testCloudPortsOn(ports []int, mode string, prior *sample, reverse bool, ticks byte, try func(int, byte) (sample, error)) (sample, error) {
	if prior == nil && ticks > cloudScoutTicks && ticks != liteTick && (reverse || mode != "cf-grpc") {
		var candidates []sample
		var stop error
		_, err := scanCloudOn(ports, mode, nil, reverse, func(port int) (sample, error) {
			if stop != nil {
				return sample{}, stop
			}
			r, e := try(port, cloudScoutTicks)
			if deniedEdge(e) || errors.Is(e, context.Canceled) {
				stop = e
			}
			r.Edge = port
			if e != nil {
				r = sample{Edge: port}
			}
			candidates = append(candidates, r)
			return r, e
		})
		if stop != nil {
			return sample{}, stop
		}
		orderRows(candidates)
		if reverse {
			n := 0
			for _, c := range candidates {
				if c.score() > 0 {
					candidates[n] = c
					n++
				}
			}
			if n > 0 {
				candidates = candidates[:n]
			} else if len(candidates) > 2 {
				candidates = candidates[:2]
			}
		}
		var failures []error
		for _, c := range candidates {
			r, e := scanCloudOn(ports, mode, &c, reverse, func(port int) (sample, error) { return try(port, ticks) })
			if e == nil {
				return r, nil
			}
			failures = append(failures, e)
			if deniedEdge(e) || errors.Is(e, context.Canceled) {
				break
			}
		}
		return sample{}, errors.Join(append(failures, err)...)
	}
	return scanCloudOn(ports, mode, prior, reverse, func(port int) (sample, error) {
		return try(port, ticks)
	})
}

func bestCloud(mode string, prior *sample, try func(int) (sample, error)) (sample, error) {
	return scanCloud(mode, prior, false, try)
}
func scanCloud(mode string, prior *sample, reverse bool, try func(int) (sample, error)) (sample, error) {
	return scanCloudOn(edgePorts, mode, prior, reverse, try)
}
func scanCloudOn(ports []int, mode string, prior *sample, reverse bool, try func(int) (sample, error)) (sample, error) {
	var best sample
	var faults []error
	for _, port := range ports {
		if !reverse && mode == "cf-grpc" && port != 443 {
			continue
		}
		if !allowedEdge(mode, strconv.Itoa(port)) || prior != nil && port != prior.Edge {
			continue
		}
		r, err := try(port)
		if !reverse && deniedEdge(err) {
			return sample{}, fmt.Errorf("%d: %w", port, err)
		}
		if err == nil && r.score() > 0 {
			r.Edge = port
			r.Mode = mode
			if r.score() > best.score() {
				best = r
			}
		} else {
			if err == nil {
				err = errors.New("no throughput")
			}
			faults = append(faults, fmt.Errorf("%d: %w", port, err))
		}
	}
	if best.Edge == 0 {
		if len(faults) == 0 {
			return sample{}, errors.New("no compatible HTTPS port")
		}
		return sample{}, errors.Join(faults...)
	}
	return best, nil
}
func cloudLabel(s sample) string {
	if s.Edge > 0 && cloudMode(s.Mode) {
		prefix := "D"
		if s.Reverse {
			prefix = "R"
		}
		return fmt.Sprintf("%s %s:%d", prefix, label(s.asProbe().m), s.Edge)
	}
	return label(s.Mode)
}
func section45(s sample) int {
	if cloudMode(s.Mode) {
		return 2
	}
	if s.Reverse {
		return 1
	}
	return 0
}
func grouped45(rows []sample) []sample {
	a := append([]sample(nil), rows...)
	sort.SliceStable(a, func(i, j int) bool { return section45(a[i]) < section45(a[j]) })
	return a
}
func id45(rows []sample, s sample) int {
	for i, x := range rows {
		if x.Mode == s.Mode && x.Reverse == s.Reverse && x.Edge == s.Edge && (!cloudMode(x.Mode) || x.Name == s.Name) {
			return i + 1
		}
	}
	return 0
}
func routeLabel45(r sample) string {
	name := cloudLabel(r)
	switch r.Mode {
	case "ws", "wss", "http", "h2c", "udp":
		name = strings.ToUpper(name)
	}
	return name
}
func row45(i int, r sample) string {
	name := routeLabel45(r)
	return fmt.Sprintf("%2d  %-16s %7.1f %7.1f %9.1f %9.1f %8.1f", i+1, name, r.RTT, r.Jitter, r.Down, r.Up, r.score())
}
func draw45(rows, rank, group []sample, light bool) {
	header("Choose a route")
	if light {
		fmt.Println(gold("  LIGHT / ~2 Mbps cap"))
	}
	colors := []string{"1;96", "1;95", "1;93"}
	titles := []string{"DIRECT", "REVERSE", "CDN"}
	top := map[int]int{}

	for j, x := range rank[:min(3, len(rank))] {
		id := id45(rows, x)
		top[id] = j + 1
	}
	prev := -1
	for i, r := range rows {
		k := section45(r)
		if k != prev {
			fmt.Println("  " + paint(colors[k], fmt.Sprintf("%-20s", titles[k])) + muted("  RTT ms  JIT ms   DL Mbps   UL Mbps    SCORE"))
			prev = k
		}
		v := row45(i, r)
		flag := ""
		if j := top[i+1]; j != 0 {
			flag = gold(fmt.Sprintf("  #%d", j))
		}
		if top[i+1] == 1 {
			v = lime(v)
		} else {
			v = paint(colors[k], v[:2]) + v[2:]
		}
		fmt.Println("  " + v + flag)
		if cloudMode(r.Mode) && r.Name != "" {
			fmt.Println(muted("      " + r.Name))
		}
	}
	routeFooter(rows, rank, group)
}
func (orig *pair) ranking(m *menuReader, domainName string, scope probeScope) (sample, bool, error) {
	p := *orig
	unlock, err := testLock()
	if err != nil {
		return sample{}, false, err
	}
	defer unlock()
	p.light = p.Split && m.testProfile() == "Light"
	p.profile = m.testProfile()
	if p.profile == "Quick" && hostWorkers() > 1 && trafficBusy() {
		p.profile = "Guard"
		fmt.Println("  Busy host / 200 ms single streams only. Full overrides protection.")
	}
	fmt.Println("  Test scope: " + scope.label())
	todo := scope.filter(p.probes(domainName))
	p.cdnFast = scope == probeCDN
	if p.cdnFast {
		todo = p.fastCDNPlan(todo, domainName, func(host string) bool {
			return isCloudflareHostname(context.Background(), host)
		})
		// A short bidirectional payload measurement, no full ranking or retest.
		if !p.light && p.profile != "Guard" {
			p.profile = "Quick"
		}
	} else {
		todo, _ = p.filterArvan(todo, domainName, func(host string) bool {
			return isArvanHostname(context.Background(), host)
		})
	}
	if len(todo) == 0 {
		return sample{}, false, errors.New("no available routes in selected category")
	}
	root, e := os.MkdirTemp("", "rv45-")

	if e != nil {
		return sample{}, false, e
	}
	defer os.RemoveAll(root)
	if e = initKeys([]string{"--dir", filepath.Join(root, "keys")}); e != nil {
		return sample{}, false, e
	}
	old := log.Writer()
	log.SetOutput(io.Discard)
	defer log.SetOutput(old)
	defer func() {
		clean, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = p.callCtx(clean, selection{Mode: "pause"})
	}()
	if p.cdnFast {
		fmt.Println("  CDN / first working authenticated route")
		r, ok, err := firstSuccessfulCDN(todo, func(i int, v probe) (sample, error) {
			if tty {
				header("CDN / first working route")
				phase := []probe{}
				for _, item := range todo {
					if item.transport() == v.transport() {
						phase = append(phase, item)
					}
				}
				step := 1
				for j, item := range phase {
					if item == v {
						step = j + 1
						break
					}
				}
				fmt.Print(liveTable(phase, map[probe]sample{}, v, step, len(phase), direction(v.rev)+" / "+label(v.m)))
				fmt.Println("  [s] Skip current    [q] Cancel")
			} else {
				fmt.Printf("  %d/%d  %s / %s\n", i+1, len(todo), direction(v.rev), label(v.m))
			}
			return controlled(func(ctx context.Context) (sample, error) {
				return p.candidateCtx(ctx, v, domainName, root, nil, edgePorts)
			})
		})
		if err != nil || !ok {
			return sample{}, false, err
		}
		orig.remember(r)
		fmt.Printf("  Selected %s / RTT %.1f ms / DOWN %.1f UP %.1f Mbps\n", pretty(r), r.RTT, r.Down, r.Up)
		return r, true, nil
	}
	if p.light {
		fmt.Println("Light check: capped at ~2 Mbps payload. Not capacity.")
	} else if p.profile == "Guard" {
		fmt.Println("  Existing traffic detected; avoiding parallel load.")
	} else if p.profile == "Quick" {
		fmt.Println("  Quick / 32 streams / approximate rates")
	} else if p.ticks(20) == 60 {
		fmt.Println("  Sustained / up to 1 GiB per direction per probe / shared bandwidth")
	} else {
		fmt.Println("  Full speed / multiple port trials / tests share bandwidth and may consume many GiB")
	}
	if p.profile == "Full" && !p.light {
		fmt.Println("  32 streams per protocol / top 3 measured again")
	} else if p.profile == "Auto" {
		fmt.Println("  16 streams per protocol / top 3 verified with 32")
	} else if !p.light && p.profile != "Guard" {
		fmt.Println("  32 streams per protocol. D shows capacity.")
	}
	test := distinctCDNPorts(func(v probe, prev *sample, ports []int) (sample, error) {
		return controlled(func(ctx context.Context) (sample, error) {
			return p.candidateCtx(ctx, v, domainName, root, prev, ports)
		})
	})
	rows, notes := liveRanking(todo, test, p.light, p.profile == "Quick")
	clean, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	_ = p.callCtx(clean, selection{Mode: "pause"})
	cancel()
	if len(rows) == 0 {
		if len(notes) == 0 {
			fmt.Println("  All tested routes responded.")
		}
		for _, n := range notes {
			fmt.Println(strconv.QuoteToASCII(n))
		}
		return sample{}, false, errors.New("no available routes")
	}
	var group []sample
	if p.Iran != "" {
		group = groupOptions(rows)
	}
	for _, x := range rows {
		orig.remember(x)
	}
	return m.chooseRank(rows, group, notes, p.light, p.profile == "Quick")
}
func (m *menuReader) chooseRank(rows, group []sample, notes []string, light bool, quick ...bool) (sample, bool, error) {
	rank := rows
	rows = grouped45(rank)
	for {
		draw45(rows, rank, group, light)
		if len(quick) > 0 && quick[0] {
			fmt.Println(muted("  Quick estimates / 0.4s per direction. Press F on dashboard for Full."))
		}
		raw, e := m.read("  Route ID          > ")
		if e != nil || raw == "0" {
			return sample{}, false, e
		}
		if strings.EqualFold(raw, "d") {
			header("Diagnostics")
			if len(notes) == 0 {
				fmt.Println("  All tested routes responded.")
			}
			for _, n := range notes {
				fmt.Println("  " + strconv.QuoteToASCII(n))
			}
			m.read("  Enter to return ")
			continue
		}
		i, _ := strconv.Atoi(raw)
		if i > 0 && i <= len(rows) {
			return rows[i-1], true, nil
		}
		if i == len(rows)+2 && len(group) >= 2 {
			picks, err := m.customOrder(rows)
			if err != nil {
				return sample{}, false, err
			}
			for _, x := range picks {
				if x.Mode == "ssh32" || x.Mode == "ssh22" {
					fmt.Println("  SSH is standalone only")
					picks = nil
					break
				}
			}
			if len(picks) == 0 {
				continue
			}
			return sample{Picks: picks}, true, nil
		}
		if i == len(rows)+1 && len(group) >= 2 {
			return sample{Picks: group}, true, nil
		}
	}
}

func (p pair) probes(domainName string) []probe {
	if p.viaCF {
		todo := []probe{{"cf-ws", false}, {"cf-grpc", false}}
		if p.IranCF != "" {
			todo = p.appendIranCDNs(todo)
		}
		return todo
	}
	todo := plan(p.cloud(), "auto")

	if p.cloud() && p.Base != 443 {
		todo = []probe{{"cf-ws", false}}
	}
	if !p.cloud() && domainName != "" {
		i := 0
		for i < len(todo) && !todo[i].rev {
			i++
		}
		todo = append(todo[:i:i], append([]probe{{"cf-ws", false}, {"cf-grpc", false}}, todo[i:]...)...)
	}
	if p.Split && p.IranCF != "" {
		todo = p.appendIranCDNs(todo)
	}
	if !p.viaCF && p.Compact && p.IP != "" && !p.cloud() {
		i := 0
		for i < len(todo) && !todo[i].rev {
			i++
		}
		todo = append(todo[:i:i], append([]probe{{"ssh22", false}}, todo[i:]...)...)
	}
	return todo
}
