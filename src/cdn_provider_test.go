package main

import (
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
