package main

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestArvanProviderDNS(t *testing.T) {
	tests := []struct {
		ips  []string
		want bool
	}{
		{[]string{"185.143.233.235", "185.143.234.235"}, true},
		{[]string{"104.16.0.1"}, false},
		{[]string{"185.143.234.235", "104.16.0.1"}, false},
		{[]string{"127.0.0.1"}, false}, {nil, false},
	}
	for _, tc := range tests {
		if isArvanAddresses(tc.ips) != tc.want {
			t.Fatal(tc)
		}
	}
}
func TestArvanDisableOnlyGRPC(t *testing.T) {
	p := pair{IranCF: "first.arvan.example", IranCDN2: "second.cf.example"}
	todo := []probe{{"tcp", false}, {"cf-ws", false}, {"cf-grpc", false}, {"cf-ws", true}, {"cf-grpc", true}, {"cdn2-ws", true}, {"cdn2-grpc", true}}
	got, disabled := p.filterArvan(todo, "direct.cf.example", func(host string) bool { return host == "first.arvan.example" })
	want := []probe{todo[0], todo[1], todo[2], todo[3], todo[5], todo[6]}
	if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(disabled, []string{"first.arvan.example"}) {
		t.Fatal(got, disabled)
	}
	if got, _ := p.filterArvan(todo, "direct.cf.example", func(string) bool { return false }); !reflect.DeepEqual(got, todo) {
		t.Fatal(got)
	}
}
func TestArvanPortsPreserveReservationsAndBenchmark(t *testing.T) {
	ports := arvanPortOrder(edgePorts)
	if !reflect.DeepEqual(ports, []int{2096, 2083, 2087, 2053, 8443, 443}) {
		t.Fatal(ports)
	}
	if !reflect.DeepEqual(arvanPortOrder([]int{443, 8443, 2083}), []int{2083, 8443, 443}) {
		t.Fatal("subset")
	}
	var tested []int
	best, err := testCloudPortsOn(ports, "cf-ws", nil, true, 4, func(p int, tick byte) (sample, error) {
		tested = append(tested, p)
		down := 1.0
		if p == 2083 {
			down = 2
		}
		return sample{Down: down, Up: down, Reverse: true}, nil
	})
	if err != nil || best.Edge != 2083 || !reflect.DeepEqual(tested, ports) {
		t.Fatal(best, err, tested)
	}
}

func TestArvanReverseFirstMeasuredPort(t *testing.T) {
	var seen []int
	s, e := testArvanReversePorts(context.Background(), edgePorts, nil, screenTick, func(ctx context.Context, p int, tick byte) (sample, error) {
		seen = append(seen, p)
		if _, ok := ctx.Deadline(); !ok || tick != screenTick {
			t.Fatal("deadline or incorrect profile")
		}
		return sample{Down: 20, Up: 15}, nil
	})
	if e != nil || s.Edge != 2096 || !reflect.DeepEqual(seen, []int{2096}) {
		t.Fatal(s, e, seen)
	}
}
func TestArvanReverseFallbackAndRetest(t *testing.T) {
	var seen []int
	try := func(ctx context.Context, p int, tick byte) (sample, error) {
		seen = append(seen, p)
		if p == 2096 {
			return sample{}, context.DeadlineExceeded
		}
		return sample{Down: 20, Up: 15}, nil
	}
	s, e := testArvanReversePorts(context.Background(), []int{443, 2083, 2096}, nil, 20, try)
	if e != nil || s.Edge != 2083 || !reflect.DeepEqual(seen, []int{2096, 2083}) {
		t.Fatal(s, e, seen)
	}
	seen = nil
	s, e = testArvanReversePorts(context.Background(), edgePorts, &s, 72, try)
	if e != nil || s.Edge != 2083 || !reflect.DeepEqual(seen, []int{2083}) {
		t.Fatal(s, e, seen)
	}
}
func TestArvanReverseCanceledAndDenied(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	count := 0
	_, e := testArvanReversePorts(ctx, edgePorts, nil, 20, func(ctx context.Context, p int, tick byte) (sample, error) {
		count++
		cancel()
		return sample{}, ctx.Err()
	})
	if count != 1 || !errors.Is(e, context.Canceled) {
		t.Fatal(count, e)
	}
	count = 0
	_, e = testArvanReversePorts(context.Background(), edgePorts, nil, 20, func(ctx context.Context, p int, tick byte) (sample, error) {
		count++
		return sample{}, &edgeStatus{code: 403, detail: "denied"}
	})
	if count != 1 || !deniedEdge(e) {
		t.Fatal(count, e)
	}
}
func TestRPCAlreadyCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if e := (pair{}).callCtx(ctx, selection{Mode: "pause"}); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
}
