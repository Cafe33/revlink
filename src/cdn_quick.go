package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
)

// Quick setup uses a short authenticated, bidirectional probe rather than
// a complete benchmark of every port. The full benchmark remains available.
func (p pair) cdnPorts(ports []int, mode string, prior *sample, reverse bool, try func(int, byte) (sample, error)) (sample, error) {
	if p.profile != "CDNQuick" {
		return testCloudPortsOn(ports, mode, prior, reverse, p.ticks(20), try)
	}
	return firstCloudOn(ports, mode, prior, reverse, func(port int) (sample, error) {
		fmt.Printf("  CDN port %d / short check\n", port)
		return try(port, cloudScoutTicks)
	})
}

func firstCloudOn(ports []int, mode string, prior *sample, reverse bool, try func(int) (sample, error)) (sample, error) {
	var faults []error
	// Respect the caller's allowed subset, but use the configured priority order.
	for _, port := range []int{2083, 2096, 2087, 2053, 8443, 443} {
		allowed := false
		for _, v := range ports {
			if v == port {
				allowed = true
				break
			}
		}
		if !allowed || !allowedEdge(mode, strconv.Itoa(port)) || prior != nil && port != prior.Edge || (!reverse && mode == "cf-grpc" && port != 443) {
			continue
		}
		r, err := try(port)
		if err == nil && r.score() > 0 {
			r.Edge, r.Mode, r.Reverse = port, mode, reverse
			return r, nil
		}
		if err == nil {
			err = errors.New("no bidirectional throughput")
		}
		faults = append(faults, fmt.Errorf("%d: %w", port, err))
		if deniedEdge(err) || errors.Is(err, context.Canceled) || errors.Is(err, errFinish) || errors.Is(err, errSkip) {
			return sample{}, errors.Join(faults...)
		}
	}
	if len(faults) == 0 {
		return sample{}, errors.New("no compatible HTTPS port")
	}
	return sample{}, errors.Join(faults...)
}

func firstCDNRoute(todo []probe, test func(probe) (sample, error)) (sample, []string, error) {
	// Prefer reverse WebSocket, then direct WebSocket; gRPC remains a fallback.
	// Preserve configured hostname priority within a category.
	var notes []string
	for _, priority := range []probe{{"cf-ws", true}, {"cf-ws", false}, {"cf-grpc", true}, {"cf-grpc", false}} {
		for _, v := range todo {
			if v.transport() != priority.m || v.rev != priority.rev {
				continue
			}
			r, err := test(v)
			if err == nil && r.score() > 0 {
				return r, notes, nil
			}
			if err == errFinish {
				return sample{}, notes, err
			}
			if err == nil {
				err = errors.New("no bidirectional throughput")
			}
			notes = append(notes, fmt.Sprintf("%s %s: %v", direction(v.rev), label(v.m), err))
		}
	}
	return sample{}, notes, errors.New("no working CDN route")
}
