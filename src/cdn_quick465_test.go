package main

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestFastCDNPlanArvanUnknownAndCloudflare(t *testing.T) {
	p := pair{IP: "192.0.2.1", IranCF: "unknown.example", IranCDN2: "cf.example", cdnControl: controlEndpoint{"cf.example", 2083}}
	todo := []probe{{"cf-ws", true}, {"cf-grpc", true}, {"cdn2-ws", true}, {"cdn2-grpc", true}}
	want := []probe{todo[2], todo[0], todo[3]}
	got := p.fastCDNPlan(todo, "", func(host string) bool { return host == "cf.example" })
	if !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
	got = p.fastCDNPlan(todo, "", func(string) bool { return false })
	if !reflect.DeepEqual(got, want[:2]) {
		t.Fatal(got)
	}
}
func TestFastCDNFirstPortNoRetest(t *testing.T) {
	var calls []int
	r, e := firstWorkingCDNPort(context.Background(), edgePorts, 2083, "cf-ws", true, nil, 4, func(_ context.Context, p int, _ byte) (sample, error) {
		calls = append(calls, p)
		return sample{Down: 10, Up: 9}, nil
	})
	if e != nil || r.Edge != 2083 || !reflect.DeepEqual(calls, []int{2083}) {
		t.Fatal(e, r, calls)
	}
}
func TestFastCDNFallbackAndStop(t *testing.T) {
	todo := []probe{{"cf-ws", true}, {"cdn2-ws", true}, {"cdn2-grpc", true}}
	var seen []probe
	r, ok, e := firstSuccessfulCDN(todo, func(i int, p probe) (sample, error) {
		seen = append(seen, p)
		if i == 0 {
			return sample{}, errors.New("timeout")
		}
		return sample{Down: 2, Up: 3, Mode: p.transport(), Edge: 2096, Reverse: true}, nil
	})
	if !ok || e != nil || r.Edge != 2096 || !reflect.DeepEqual(seen, todo[:2]) {
		t.Fatal(ok, e, seen)
	}
}
func TestFastCDNCancel(t *testing.T) {
	todo := []probe{{"cf-ws", true}, {"cdn2-ws", true}}
	n := 0
	_, ok, e := firstSuccessfulCDN(todo, func(int, probe) (sample, error) { n++; return sample{}, errFinish })
	if n != 1 || ok || e != nil {
		t.Fatal(n, ok, e)
	}
}
