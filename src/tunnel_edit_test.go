package main

import "testing"

func TestSwapIP(t *testing.T) {
	raw := "ExecStart=/opt/revlink-v42/revlink direct-client --connect 1.2.3.4:30001 --fw-peer 1.2.3.4 --other 11.2.3.45 1.2.3.40"
	out, n := swapIP(raw, "1.2.3.4", "5.6.7.8")
	want := "ExecStart=/opt/revlink-v42/revlink direct-client --connect 5.6.7.8:30001 --fw-peer 5.6.7.8 --other 11.2.3.45 1.2.3.40"
	if n != 2 || out != want {
		t.Fatal(n, out)
	}
	if _, n := swapIP(`{"Endpoint":"1.2.3.4:30001"}`, "1.2.3.4", "5.6.7.8"); n != 1 {
		t.Fatal("json", n)
	}
}
