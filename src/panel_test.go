package main

import (
	"fmt"
	"os"
	"testing"
)

func TestDashboard(t *testing.T) {
	r := record{Name: "revlink-v42-bridge-a120abcd4567", Kind: "Iran 6009,6010", Transport: "Reverse REALITY"}
	p := panelData(r, "ActiveState=active MemoryCurrent=12582912 UnitFileState=enabled", "Portal ready=8 in_progress=51 down_mbps=35.1 up_mbps=8.5")
	if p.mem != "12.0" || p.ports != "6009,6010" || p.streams != "51" || p.down != "35.1" || p.rtt != "-" {
		t.Fatal(p)
	}
	if panelData(r, "ActiveState=inactive", "Portal ready=3 in_progress=4").streams != "-" {
		t.Fatal("stale")
	}
	if os.Getenv("PANEL_RENDER") == "1" {
		demo = true
		tty = true
		rows := demoPanelRows()
		fmt.Println("SNAP")
		panelHome(rows)
		for _, v := range rows {
			fmt.Println("SNAP")
			panelDetail(v)
		}
		fmt.Println("ENDSNAP")
	}
}

func TestTunnelNumber(t *testing.T) {
	for n, want := range map[int]string{1: "[1] ", 2: "[2] ", 5: "[5] ", 10: "[10]", 100: "[100]"} {
		if got := tunnelNumber(n); got != want {
			t.Errorf("%d: got %q want %q", n, got, want)
		}
	}
}
