package main

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestQuickCDNFirstWorkingPort(t *testing.T) {
	var got []int
	p := pair{profile: "CDNQuick"}
	r, e := p.cdnPorts([]int{443, 2096, 2083, 8443}, "cf-ws", nil, true, func(port int, ticks byte) (sample, error) {
		got = append(got, port)
		if ticks != cloudScoutTicks {
			t.Fatal(ticks)
		}
		if port == 2083 {
			return sample{}, errors.New("timeout")
		}
		return sample{Down: 1, Up: 1, RTT: 20}, nil
	})
	if e != nil || r.Edge != 2096 || !reflect.DeepEqual(got, []int{2083, 2096}) || !r.Reverse {
		t.Fatal(r, e, got)
	}
}
func TestQuickCDN443LastAndDenied(t *testing.T) {
	var got []int
	_, err := firstCloudOn(edgePorts, "cf-ws", nil, true, func(port int) (sample, error) {
		got = append(got, port)
		if port == 443 {
			return sample{Down: 1, Up: 1}, nil
		}
		return sample{}, errors.New("not ready")
	})
	if err != nil || !reflect.DeepEqual(got, []int{2083, 2096, 2087, 2053, 8443, 443}) {
		t.Fatal(err, got)
	}
	calls := 0
	_, err = firstCloudOn(edgePorts, "cf-ws", nil, true, func(int) (sample, error) { calls++; return sample{}, &edgeStatus{403, "denied"} })
	if !deniedEdge(err) || calls != 1 {
		t.Fatal(err, calls)
	}
	calls = 0
	_, err = firstCloudOn(edgePorts, "cf-ws", nil, true, func(int) (sample, error) { calls++; return sample{}, context.Canceled })
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatal(err, calls)
	}
}
func TestQuickCDNReverseWSSFirst(t *testing.T) {
	todo := []probe{{"cf-grpc", false}, {"cf-ws", false}, {"cf-grpc", true}, {"cf-ws", true}, {"cdn2-ws", true}}
	var got []probe
	r, notes, e := firstCDNRoute(todo, func(v probe) (sample, error) {
		got = append(got, v)
		if v.m == "cf-ws" {
			return sample{}, errors.New("unavailable")
		}
		return sample{Mode: v.transport(), Reverse: v.rev, Down: 1, Up: 1, Edge: 2083}, nil
	})
	if e != nil || r.Edge != 2083 || len(notes) != 1 || !reflect.DeepEqual(got, []probe{todo[3], todo[4]}) {
		t.Fatal(r, notes, e, got)
	}
}
