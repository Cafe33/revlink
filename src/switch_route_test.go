package main

import "testing"

func TestRouteKeys(t *testing.T) {
	for _, stop := range []int{2, 4, 5} {
		n := 0
		rows, _ := rankedTwice([]probe{{"tcp", false}, {"ws", false}, {"http", false}}, func(v probe, _ *sample) (sample, error) {
			n++
			if n == stop {
				return sample{}, errFinish
			}
			if v.m == "ws" {
				return sample{}, errSkip
			}
			return sample{Mode: v.m, Down: 10, Up: 20, RTT: 1}, nil
		}, func(int, int, string) {})
		if n != stop || len(rows) != min(stop-1, 2) {
			t.Fatal(n, rows)
		}
		var p pair
		for _, r := range rows {
			p.remember(r)
			p.remember(r)
		}
		if len(*p.tested) != len(rows) {
			t.Fatal("duplicate")
		}
	}
}
