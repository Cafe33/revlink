package main

import (
	"fmt"
	"strconv"
)

// Categories mirror the result table: CDN transports, including both Iran
// hostnames, are separate from direct and reverse non-CDN transports.
type probeScope int

const (
	probeAll probeScope = iota + 1
	probeReverse
	probeDirect
	probeCDN
	probeCDNBenchmark
)

func (scope probeScope) label() string {
	switch scope {
	case probeAll:
		return "Test all protocols"
	case probeReverse:
		return "Reverse only (non-CDN)"
	case probeDirect:
		return "Direct only (non-CDN)"
	case probeCDN:
		return "CDN quick (first working route)"
	case probeCDNBenchmark:
		return "CDN benchmark (all routes)"
	}
	return "Unknown"
}

func (scope probeScope) filter(todo []probe) []probe {
	var selected []probe
	for _, v := range todo {
		cdn := cloudMode(v.transport())
		if scope == probeAll ||
			scope == probeReverse && v.rev && !cdn ||
			scope == probeDirect && !v.rev && !cdn ||
			(scope == probeCDN || scope == probeCDNBenchmark) && cdn {
			selected = append(selected, v)
		}
	}
	return selected
}

func (m *menuReader) chooseProbeScope(todo []probe) (probeScope, bool, error) {
	header("Protocol test / Iran")
	fmt.Println(muted("  Choose routes to test. CDN quick stops on the first working route."))
	for s := probeAll; s <= probeCDNBenchmark; s++ {
		n := len(s.filter(todo))
		status := fmt.Sprintf("%d routes", n)
		if n == 0 {
			status = "unavailable"
		}
		fmt.Printf("  %s %-39s %s\n", aqua(fmt.Sprintf("[%d]", s)), s.label(), muted(status))
	}
	fmt.Println("  " + aqua("[0]") + " Cancel")
	line()
	for {
		raw, err := m.read("  Test scope [1] > ")
		if err != nil || raw == "0" {
			return 0, false, err
		}
		if raw == "" {
			raw = "1"
		}
		n, err := strconv.Atoi(raw)
		s := probeScope(n)
		if err != nil || s < probeAll || s > probeCDNBenchmark {
			fmt.Println(gold("  Enter 1, 2, 3, 4, 5 or 0."))
			continue
		}
		if len(s.filter(todo)) == 0 {
			fmt.Println(gold("  No available routes in this category. Choose another."))
			continue
		}
		return s, true, nil
	}
}
