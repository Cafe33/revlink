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
	if mode == "cf-grpc" {
		return port == "443"
	}
	if mode != "cf-ws" {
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
	ln, e := net.Listen("tcp", ":"+strconv.Itoa(s.Edge))
	if e != nil {
		return nil, e
	}
	h := newHub(n)
	h.control.Close()
	ctx, cancel := context.WithCancel(context.WithValue(ctx, cfKey{}, h))
	srv := &http.Server{Handler: h, HTTP2: h2Settings(), TLSConfig: h.originTLS(), ReadHeaderTimeout: 6 * time.Second, IdleTimeout: 90 * time.Second}
	p.IP = n
	inner, e := p.runChosen(ctx, s, root, host)
	if e != nil {
		cancel()
		ln.Close()
		return nil, e
	}
	go func() {
		if e := srv.ServeTLS(edgeOnly{ln}, "", ""); e != nil && !errors.Is(e, http.ErrServerClosed) {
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
	if p.ctrl != 0 && nativeLink(v.m) {
		_, _, dev, _ := greEnds(p.Pin)
		if _, err := net.InterfaceByName(dev); err == nil {
			return sample{}, errors.New("native interface already in use, preserved during retest")
		}
	}
	if p.cloud() {
		s, e := p.testDirection(v.m, domainName, root, false)
		s.Name = domainName
		return s, e
	}
	if cloudMode(v.m) {
		ports := edgePorts
		if v.m == "cf-grpc" {
			ports = ports[:1]
		}
		if prior != nil {
			ports = []int{prior.Edge}
		}
		var causes []error
		for _, port := range ports {
			e := p.call(selection{Mode: v.m, SNI: domainName, Edge: port})
			if e == nil {
				key, _ := base64.RawURLEncoding.DecodeString(p.Token)
				r, err := measure(context.Background(), v.m, net.JoinHostPort(domainName, strconv.Itoa(port)), domainName, p.Pin, key, p.ticks(20))
				if err == nil && r.score() > 0 {
					r.Name = domainName
					r.Edge = port
					return r, nil
				}
				e = err
			}
			causes = append(causes, fmt.Errorf("%d: %v", port, e))
		}
		return sample{}, errors.Join(causes...)
	}
	if v.m != "reality" {
		return p.testDirection(v.m, "", root, v.rev)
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
	var best sample
	var faults []error
	for _, name := range names {
		var s sample
		var e error
		if v.rev {
			s, e = p.reverseTest(context.Background(), v.m, name, root, ticks)
		} else {
			if e = p.call(selection{Mode: v.m, SNI: name}); e == nil {
				key, _ := base64.RawURLEncoding.DecodeString(p.Token)
				s, e = measure(context.Background(), v.m, p.addr(v.m), name, p.Pin, key, ticks)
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
		y, e := test(probe{x.Mode, x.Reverse}, &x)
		if e != nil || y.score() <= 0 {
			notes = append(notes, fmt.Sprintf("Retest failed %s: %v", pretty(x), e))
			continue
		}
		notes = append(notes, y.detail("Retest"))
		notes = append(notes, fmt.Sprintf("%s  score %.1f -> %.1f", pretty(x), x.score(), y.score()))
		x.Down = (x.Down + y.Down) / 2
		x.Up = (x.Up + y.Up) / 2
		x.RTT = (x.RTT + y.RTT) / 2
		x.Jitter = (x.Jitter + y.Jitter) / 2
		final = append(final, x)
	}
	orderRows(final)
	return final, notes
}
func row45(i int, r sample) string {
	return fmt.Sprintf(" %2d  %-7s  %-12s %6.1f %6.1f %8.1f %8.1f %7.1f ", i+1, direction(r.Reverse), clipPanel(label(r.Mode), 12), r.RTT, r.Jitter, r.Down, r.Up, r.score())
}

const batchSize = 6

func pageCount(n int) int { return max(1, (n-3+batchSize-1)/batchSize) }
func render45(rows, group []sample, light ...bool) {
	routePage(rows, group, 0, len(light) > 0 && light[0])
}
func routePage(rows, group []sample, page int, light bool) {
	header("Route ranking")
	if light {
		fmt.Println(gold("  LIGHT / ~2 Mbps cap"))
	}
	width := len(row45(0, sample{Mode: "tcp"}))
	fmt.Printf("  %s   %d passed   %s\n", aqua("TOP 3"), len(rows), muted("RTT & jitter in ms   /   rates in Mbps"))
	fmt.Println(muted(fmt.Sprintf("    ID  %-7s  %-12s %6s %6s %8s %8s %7s", "PATH", "PROTOCOL", "RTT", "JITTER", "DOWN", "UP", "SCORE")))
	fmt.Println("  " + aqua("┌"+strings.Repeat("─", width)+"┐"))
	for i, x := range rows[:min(3, len(rows))] {
		v := row45(i, x)
		if i == 0 {
			v = lime(v)
		}
		fmt.Println("  " + aqua("│") + v + aqua("│"))
	}
	fmt.Println("  " + aqua("└"+strings.Repeat("─", width)+"┘"))
	start := 3 + page*batchSize
	for i := start; i < min(start+batchSize, len(rows)); i++ {
		fmt.Println("   " + row45(i, rows[i]))
	}
	if pageCount(len(rows)) > 1 {
		fmt.Printf("  %s   %d / %d      %s    %s\n", muted("More routes"), page+1, pageCount(len(rows)), panelKey("p", "Previous"), panelKey("n", "Next"))
	}
	barPanel()
	if len(rows) > 0 {
		fmt.Println("  " + lime("[1] Recommended") + "   " + pretty(rows[0]) + "   " + muted(clipPanel(cleanPanel(rows[0].Name), 26)))
	}
	if len(group) >= 2 {
		var ids []string
		for _, g := range group {
			for i, x := range rows {
				if g.Mode == x.Mode && g.Reverse == x.Reverse && g.Edge == x.Edge {
					ids = append(ids, fmt.Sprintf("%d", i+1))
					break
				}
			}
		}
		fmt.Printf("  %s      %s\n", gold(fmt.Sprintf("[%02d] Balancer", len(rows)+1)), strings.Join(ids, "  →  "))
		fmt.Println("  " + aqua(fmt.Sprintf("[%d] Custom order", len(rows)+2)) + "  Choose 2 or 3 routes by priority")
	}
}
func (p pair) ranking(m *menuReader, domainName string) (sample, bool, error) {
	unlock, err := testLock()
	if err != nil {
		return sample{}, false, err
	}
	defer unlock()
	p.light = p.Split && lightRequested()
	todo := plan(p.cloud(), "auto")
	if !p.cloud() && domainName != "" {
		todo = append(todo, probe{"cf-ws", false}, probe{"cf-grpc", false})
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
	defer p.call(selection{Mode: "pause"})
	if p.light {
		fmt.Println("Light check: capped at ~2 Mbps payload. Not capacity.")
	} else if p.ticks(20) == 60 {
		fmt.Println("  Sustained / up to 1 GiB per direction per probe / shared bandwidth")
	} else {
		fmt.Println("  Full speed / up to 11 GiB + overhead / tests share server capacity")
	}
	rows, notes := liveRanking(todo, func(v probe, prev *sample) (sample, error) { return p.candidate(v, domainName, root, prev) }, p.light)
	p.call(selection{Mode: "pause"})
	if len(rows) == 0 {
		for _, n := range notes {
			fmt.Println(strconv.QuoteToASCII(n))
		}
		return sample{}, false, errors.New("no available routes")
	}
	var group []sample
	if p.Iran != "" {
		group = groupOptions(rows)
	}
	return m.chooseRank(rows, group, notes, p.light)
}
func (m *menuReader) chooseRank(rows, group []sample, notes []string, light bool) (sample, bool, error) {
	page := 0
	for {
		routePage(rows, group, page, light)
		raw, e := m.read("  Route ID  /  D details  /  0 back   > ")
		if e != nil || raw == "0" {
			return sample{}, false, e
		}
		switch strings.ToLower(raw) {
		case "n":
			page = (page + 1) % pageCount(len(rows))
			continue
		case "p":
			page = (page + pageCount(len(rows)) - 1) % pageCount(len(rows))
			continue
		}
		if strings.EqualFold(raw, "d") {
			header("Diagnostics")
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
