package main

import (
	"errors"
	"slices"
	"strings"
)

func parseIranCDNs(raw string) (string, string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", nil
	}
	a, b, two := strings.Cut(raw, ",")
	first, err := domain(strings.TrimSpace(a))
	if err != nil || !two {
		return first, "", err
	}
	second, err := domain(strings.TrimSpace(b))
	if err != nil || second == first {
		return "", "", errors.New("expected two distinct Iran CDN names")
	}
	return first, second, nil
}

func (p pair) hasIranCDN(n string) bool { return n != "" && (n == p.IranCF || n == p.IranCDN2) }

func (p pair) appendIranCDNs(todo []probe) []probe {
	todo = append(todo, probe{"cf-ws", true}, probe{"cf-grpc", true})
	if p.IranCDN2 != "" {
		todo = append(todo, probe{"cdn2-ws", true}, probe{"cdn2-grpc", true})
	}
	return todo
}

// The ranking runs both protocols for the first hostname before the second.
// Reserve only winners, and keep reservations local to this test run.
func distinctCDNPorts(test func(probe, *sample, []int) (sample, error)) func(probe, *sample) (sample, error) {
	secondPorts := slices.Clone(edgePorts)
	return func(v probe, prior *sample) (sample, error) {
		ports := edgePorts
		if v.rev && v.m != v.transport() {
			ports = secondPorts
		}
		r, err := test(v, prior, ports)
		if err == nil && prior == nil && v.rev && cloudMode(v.m) && r.Edge > 0 && r.score() > 0 {
			secondPorts = slices.DeleteFunc(secondPorts, func(port int) bool { return port == r.Edge })
		}
		return r, err
	}
}

// Keep the display slots distinct during ranking. Only wire transport names
// and the exact paired hostname are sent to the agent.
func (v probe) transport() string {
	switch v.m {
	case "cdn2-ws":
		return "cf-ws"
	case "cdn2-grpc":
		return "cf-grpc"
	}
	return v.m
}
func (s sample) asProbe() probe {
	if s.cdn2 && s.Reverse && cloudMode(s.Mode) {
		return probe{"cdn2-" + strings.TrimPrefix(s.Mode, "cf-"), true}
	}
	return probe{s.Mode, s.Reverse}
}
