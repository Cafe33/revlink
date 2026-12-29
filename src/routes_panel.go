package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func routeTitle(s sample) string {
	if len(s.Picks) > 0 {
		return "Balancer"
	}
	return pretty(s)
}
func (m *menuReader) confirmRoute(r record, s sample) (bool, error) {
	header("Review change")
	fmt.Println("  Current    " + cleanPanel(r.Transport))
	fmt.Println("  Selected   " + aqua(routeTitle(s)))
	for _, x := range append([]sample{s}, s.Picks...) {
		if x.Mode != "" {
			if x.Down == 0 && x.Up == 0 {
				fmt.Println("  " + pretty(x))
			} else {
				fmt.Printf("  %-23s  %5.1f ms   ↓ %.1f   ↑ %.1f Mbps\n", pretty(x), x.RTT, x.Down, x.Up)
			}
			if x.Name == "" {
				fmt.Println("  SNI        off")
			} else {
				fmt.Println("  Host       " + cleanPanel(x.Name))
			}
		}
	}
	fmt.Println("  Keep ports " + cleanPanel(strings.TrimPrefix(r.Kind, "Iran ")))
	if !demo {
		fmt.Println(gold("  Sessions reconnect. Old Iran unit stays disabled on success."))
	}
	ans, e := m.read("  [1] Apply   [0] Cancel   > ")
	return ans == "1" && e == nil, e
}
func replacementPorts(r record) ([]int, error) {
	if !r.Entry || !unitID.MatchString(r.Name) || !strings.HasPrefix(r.Kind, "Iran ") {
		return nil, errors.New("Iran customer entry required")
	}
	ports, e := parsePorts(strings.ReplaceAll(strings.TrimPrefix(r.Kind, "Iran "), " ", ""))
	if e != nil || len(ports) == 0 {
		return nil, errors.New("cannot recover existing ports")
	}
	return ports, nil
}
func (m *menuReader) retest(r record) error {
	ports, e := replacementPorts(r)
	if e != nil {
		return e
	}
	if readPanelRow(r).state != "active" {
		return errors.New("start this entry first")
	}
	header("Retest all routes")
	fmt.Println("  Keep TCP " + formatPorts(ports) + " / existing tunnel stays up during tests.")
	p, e := storedRoute(filepath.Join(stateRoot, r.Name))
	if os.IsNotExist(e) {
		fmt.Println(gold("  No saved pairing for this tunnel."))
		fmt.Println("  It was made by an older build or with an RV42 code. Paste a Kharej code once:")
		fmt.Println("  RV45/RV46 codes are saved, and later retests run without asking.")
		return m.joinWith(&r)
	}
	if e != nil {
		return e
	}
	fmt.Println("  Saved pairing / bandwidth shared with existing traffic")
	if e = p.renewRoute(); e != nil {
		return fmt.Errorf("saved retest unavailable, check both builds: %w", e)
	}
	defer p.call(selection{Mode: "pause"})
	s, ok, e := p.ranking(m, p.domainName)
	if e != nil || !ok {
		return e
	}
	return m.applyRoute(r, p, s)
}
func (m *menuReader) applyRoute(r record, p pair, s sample) error {
	ports, e := replacementPorts(r)
	if e != nil {
		return e
	}
	for _, port := range ports {
		if p.reserved(port) {
			return fmt.Errorf("link conflicts with customer port %d", port)
		}
	}
	fmt.Println("  Pairing peer " + cleanPanel(p.IP))
	ok, e := m.confirmRoute(r, s)
	if e != nil || !ok {
		return e
	}
	old := readPanelRow(r)
	if old.state != "active" {
		return errors.New("state changed, cancelled")
	}
	return swapRoute(r.Name+".service", old.boot == "enabled", system, func(next *string) error {
		if len(s.Picks) > 0 {
			e = installGroup(p, s.Picks, ports, next)
		} else {
			e = attach(p, selection{Mode: s.Mode, SNI: s.Name, Edge: s.Edge, Ports: ports, Reverse: s.Reverse}, s.Name, next)
		}
		return e
	}, func() error {
		if p.ctrl == 0 {
			return nil
		}
		err := p.call(selection{Mode: "finalize"})
		if err != nil {
			err = p.call(selection{Mode: "finalize"})
		}
		return err
	})
}
func swapRoute(old string, boot bool, ctl func(...string) error, start func(*string) error, finish ...func() error) error {
	if e := ctl("stop", old); e != nil {
		return e
	}
	var next string
	e := start(&next)
	if e == nil && next == "" {
		e = errors.New("missing replacement unit")
	}
	if e == nil {
		e = ctl("is-active", "--quiet", next)
	}
	if e == nil {
		if boot {
			e = ctl("disable", old)
		} else {
			e = ctl("disable", next)
		}
	}
	if e == nil && len(finish) > 0 {
		e = finish[0]()
	}
	if e == nil {
		return nil
	}
	if next != "" {
		e = errors.Join(e, ctl("disable", "--now", next))
	}
	if boot {
		e = errors.Join(e, ctl("enable", old))
	}
	if restoreErr := ctl("start", old); restoreErr != nil {
		return errors.Join(e, fmt.Errorf("restore %s: %w", old, restoreErr))
	}
	if restoreErr := ctl("is-active", "--quiet", old); restoreErr != nil {
		return errors.Join(e, fmt.Errorf("previous service %s did not become active: %w", old, restoreErr))
	}
	return fmt.Errorf("replacement failed; previous service %s started again: %w", old, e)
}
func (m *menuReader) demoRetest(x *panelRow, instant ...bool) error {
	todo := append(plan(false, "auto"), probe{"cf-ws", false}, probe{"cf-grpc", false}, probe{"cf-ws", true}, probe{"cf-grpc", true})
	n := 0
	quick := len(instant) > 0 && instant[0]
	test := func(v probe, prev *sample) (sample, error) {
		n++
		if tty && !quick {
			time.Sleep(115 * time.Millisecond)
		}
		if v.m == "ipip" {
			return sample{}, errors.New("demo: no interface")
		}
		return sample{Mode: v.m, Reverse: v.rev, Down: float64(485 + n*137%790), Up: float64(210 + n*91%432), RTT: float64(358+n*41%340) / 10, Jitter: float64(3+n*5%47) / 10}, nil
	}
	var rows []sample
	var notes []string
	if quick {
		rows, notes = rankedTwice(todo, test, func(int, int, string) {})
	} else {
		rows, notes = liveRanking(todo, test)
	}
	for i, x := range rows {
		if x.Mode == "cf-ws" {
			rows[i].Edge = 8443
		}
		if x.Mode == "cf-grpc" {
			rows[i].Edge = 443
		}
	}
	s, ok, e := m.chooseRank(rows, groupOptions(rows), notes, false)
	if e != nil || !ok {
		return e
	}
	ok, e = m.confirmRoute(x.rec, s)
	if e != nil || !ok {
		return e
	}
	x.route = routeTitle(s)
	x.rec.Transport = x.route
	if len(s.Picks) > 0 {
		s = s.Picks[0]
	}
	x.rtt = fmt.Sprintf("%.1f", s.RTT)
	x.down = fmt.Sprintf("%.1f", s.Down)
	x.up = fmt.Sprintf("%.1f", s.Up)
	return nil
}
