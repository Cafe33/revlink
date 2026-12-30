package main

import "testing"

func TestSelect460(t *testing.T) {
	for _, c := range []struct {
		d, age         int64
		pending        int32
		saturated, win bool
	}{
		{81000, 0, 0, false, false}, {40000, 0, 0, false, true}, {40000, fresh460, 0, false, false}, {40000, 0, 0, true, false}, {84000, 0, 16, false, true}} {
		var a, b lane
		now := fresh460 * 2
		a.record460(84000, now)
		a.pending.Store(c.pending)
		b.record460(c.d, now-c.age)
		if c.saturated {
			b.capacityUntil.Store(now + 1)
		}
		x := []*lane{&a, &b}
		n := orderLoaded(x, now)
		prefer460(x[:n], now)
		if (x[0] == &b) != c.win {
			t.Fatal(c)
		}
	}
}
