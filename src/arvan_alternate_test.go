package main

import (
	"context"
	"net"
	"reflect"
	"testing"
	"time"
)

func TestArvanAlternateAddresses(t *testing.T) {
	dns := []string{"185.143.233.235", "185.143.234.235"}
	got := withArvanAlternates(dns, []string{"185.143.234.5", "185.143.234.6", "104.16.0.1", "127.0.0.1", "bogus"})
	want := []string{"185.143.233.235", "185.143.234.5", "185.143.234.235", "185.143.233.5", "185.143.234.6"}
	if !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
	for _, list := range [][]string{{"104.16.0.1"}, {"185.143.233.235", "104.16.0.1"}, nil} {
		if x := withArvanAlternates(list, []string{"185.143.234.6"}); !reflect.DeepEqual(x, list) {
			t.Fatal(x)
		}
	}
	if !reflect.DeepEqual(withArvanAlternates([]string{"185.143.234.5"}, nil), []string{"185.143.234.5", "185.143.233.5"}) {
		t.Fatal("duplicate IP")
	}
}
func TestArvanAlternateWithUnreachableDNS(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	list := withArvanAlternates([]string{"185.143.233.235", "185.143.234.235"}, nil)
	d := linkDialer{mode: "cf-ws", edgePort: "2096"}
	a, b := net.Pipe()
	defer b.Close()
	c, e := d.fastTCP(ctx, list, func(cx context.Context, network, addr string) (net.Conn, error) {
		if addr == arvanVerifiedAlternate+":2096" {
			return a, nil
		}
		<-cx.Done()
		return nil, cx.Err()
	})
	if e != nil || c != a || list[d.edgeStart.Load()] != arvanVerifiedAlternate {
		t.Fatal(e, list, d.edgeStart.Load())
	}
	c.Close()
}
func TestExplicitEdgeAddressDoesNotExpand(t *testing.T) {
	d := linkDialer{mode: "cf-ws", pick: edgeChoice{IPs: []string{"185.143.234.235"}}}
	got, e := d.edgeCandidates(context.Background())
	if e != nil || !reflect.DeepEqual(got, d.pick.IPs) {
		t.Fatal(got, e)
	}
}
