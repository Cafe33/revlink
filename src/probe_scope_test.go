package main

import (
	"bufio"
	"reflect"
	"strings"
	"testing"
)

func TestProbeScopeAllCategories(t *testing.T) {
	todo := []probe{{"tcp", false}, {"reality", false}, {"ssh22", false}, {"tcp", true},
		{"gre", true}, {"cf-ws", false}, {"cf-grpc", true}, {"cdn2-ws", true}, {"cdn2-grpc", true}}
	for _, tc := range []struct {
		s    probeScope
		want []probe
	}{
		{probeAll, todo},
		{probeReverse, []probe{todo[3], todo[4]}},
		{probeDirect, todo[:3]},
		{probeCDN, todo[5:]},
		{probeCDNBenchmark, todo[5:]},
	} {
		got := tc.s.filter(todo)
		if !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("%v: got %v want %v", tc.s, got, tc.want)
		}
	}
}

func TestProbeScopeRealPlans(t *testing.T) {
	p := pair{IP: "198.51.100.1", Iran: "203.0.113.1", Split: true, Compact: true, IranCF: "first.example", IranCDN2: "second.example", FallbackHost: "backup.example"}
	all := p.probes(p.FallbackHost)
	direct, reverse, cdn := probeDirect.filter(all), probeReverse.filter(all), probeCDN.filter(all)
	if len(direct) == 0 || len(reverse) == 0 || len(cdn) != 6 || len(all) != len(direct)+len(reverse)+len(cdn) {
		t.Fatalf("unexpected plan counts: %d %d %d %d", len(all), len(direct), len(reverse), len(cdn))
	}
	p.viaCF = true
	fallback := p.probes(p.FallbackHost)
	if len(probeDirect.filter(fallback)) != 0 || len(probeReverse.filter(fallback)) != 0 || !reflect.DeepEqual(probeCDN.filter(fallback), fallback) {
		t.Fatalf("fallback must be CDN only: %v", fallback)
	}
}

func TestProbeScopeChoice(t *testing.T) {
	todo := []probe{{"tcp", false}, {"tcp", true}, {"cf-grpc", true}}
	for _, tc := range []struct {
		input string
		want  probeScope
		ok    bool
	}{
		{"1\n", probeAll, true}, {"2\n", probeReverse, true}, {"3\n", probeDirect, true}, {"4\n", probeCDN, true}, {"5\n", probeCDNBenchmark, true},
		{"9\nno\n4\n", probeCDN, true}, {"\n", probeAll, true}, {"0\n", 0, false},
	} {
		m := menuReader{input: bufio.NewScanner(strings.NewReader(tc.input))}
		got, ok, err := m.chooseProbeScope(todo)
		if err != nil || ok != tc.ok || got != tc.want {
			t.Fatalf("%q: %v %v %v", tc.input, got, ok, err)
		}
	}
	m := menuReader{input: bufio.NewScanner(strings.NewReader("3\n2\n4\n"))}
	s, ok, e := m.chooseProbeScope([]probe{{"cf-ws", false}})
	if s != probeCDN || !ok || e != nil {
		t.Fatal(s, ok, e)
	}
	m = menuReader{input: bufio.NewScanner(strings.NewReader(""))}
	if _, ok, e = m.chooseProbeScope(todo); ok || e == nil {
		t.Fatal("EOF should cancel")
	}
}
