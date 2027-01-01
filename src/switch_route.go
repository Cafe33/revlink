package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

var errFinish = errors.New("finished by user")
var errSkip = errors.New("skipped")

func controlled(run func(context.Context) (sample, error)) (sample, error) {
	ctx, cancel := context.WithCancel(context.Background())
	var key byte
	join := routeKeys(ctx, func(k byte) { key = k; cancel() })
	x, e := run(ctx)
	cancel()
	join()
	if key == 'q' {
		return sample{}, errFinish
	}
	if key == 's' {
		return sample{}, errSkip
	}
	return x, e
}

type routeStat struct {
	Mode          string
	Reverse       bool
	Down, Up, RTT float64
}

func (p *pair) remember(x sample) {
	if p.tested == nil {
		p.tested = &[]routeStat{}
	}
	v := routeStat{x.asProbe().m, x.Reverse, x.Down, x.Up, x.RTT}
	for i, s := range *p.tested {
		if s.Mode == v.Mode && s.Reverse == x.Reverse {
			(*p.tested)[i] = v
			return
		}
	}
	*p.tested = append(*p.tested, v)
}
func (m *menuReader) switchProtocol(r record) error {
	if readPanelRow(r).state != "active" {
		return errors.New("start this entry first")
	}
	p, e := storedRoute(filepath.Join(stateRoot, r.Name))
	if e != nil {
		return e
	}
	choices := p.probes(p.domainName)
	header("Switch protocol")
	fmt.Println("  ID   ROUTE                         LAST RTT     DOWN       UP (Mbps)")
	for i, v := range choices {
		status := "no saved result"
		if p.tested != nil {
			for _, s := range *p.tested {
				if s.Mode == v.m && s.Reverse == v.rev {
					status = fmt.Sprintf("%7.1f ms %8.1f %8.1f", s.RTT, s.Down, s.Up)
				}
			}
		}
		fmt.Printf("  %2d   %-30s %s\n", i+1, direction(v.rev)+" / "+label(v.m), status)
	}
	a, e := m.read("  Test one route / 0 back > ")
	if e != nil || a == "0" || a == "" {
		return e
	}
	i, e := strconv.Atoi(a)
	if e != nil || i < 1 || i > len(choices) {
		return errors.New("invalid route")
	}
	v := choices[i-1]
	ports := edgePorts
	if cloudMode(v.transport()) {
		p.profile = "CDNQuick"
	}
	if v.rev && cloudMode(v.transport()) {
		for {
			raw, err := m.read("  CDN origin port (2083,2096,2087,2053,8443,443 / Enter quick auto / 0 back) > ")
			if err != nil || raw == "0" {
				return err
			}
			if raw == "" {
				break
			}
			if !allowedEdge(v.transport(), raw) {
				fmt.Println("  Select one of the listed HTTPS ports.")
				continue
			}
			port, _ := strconv.Atoi(raw)
			ports = []int{port}
			break
		}
	}
	unlock, e := testLock()
	if e != nil {
		return e
	}
	defer unlock()
	root, e := os.MkdirTemp("", "rv-switch-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(root)
	if e = initKeys([]string{"--dir", filepath.Join(root, "keys")}); e != nil {
		return e
	}
	if e = p.renewRoute(); e != nil {
		return e
	}
	fmt.Println("  Testing", direction(v.rev), label(v.m), " / [q] Cancel")
	x, e := controlled(func(ctx context.Context) (sample, error) {
		return p.candidateCtx(ctx, v, p.domainName, root, nil, ports)
	})
	p.call(selection{Mode: "pause"})
	if e == errFinish || e == errSkip {
		return nil
	}
	if e != nil {
		return e
	}
	if x.score() <= 0 {
		return errors.New("test failed, unchanged")
	}
	fmt.Printf("  RTT %.1f ms   DOWN %.1f   UP %.1f Mbps\n", x.RTT, x.Down, x.Up)
	p.remember(x)
	return m.applyRoute(r, p, x)
}
