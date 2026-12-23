package main

import "testing"

func TestSavedRole(t *testing.T) {
	a := record{Name: "revlink-v42-portal-123456abcdef"}
	b := record{Name: "revlink-v42-bridge-123456abcdef", Entry: true}
	for i, v := range []struct {
		list []record
		want int
	}{{nil, 0}, {[]record{a}, 1}, {[]record{a, a}, 1}, {[]record{b}, 2}, {[]record{a, b}, 0}, {[]record{b, a}, 0}, {[]record{{Name: b.Name}}, 0}} {
		if got := savedRole(v.list); got != v.want {
			t.Fatalf("case %d got %d", i, got)
		}
	}
}
