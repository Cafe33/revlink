package main

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
)

func demoPanelRows() []panelRow {
	var list []panelRow
	for i, it := range []struct{ name, route, ports, peer, mem, live, rtt, down, up string }{
		{"ea240da319e0", "Reverse REALITY", "6001, 6002", "203.0.113.8:31580", "31.6", "128", "41", "216.8", "36.2"},
		{"bd1020cc28e4", "Direct HTTPS/H2", "443", "203.0.113.9:15417", "18.4", "42", "38", "81.4", "12.5"},
		{"fb70328cd231", "Balancer", "8080, 8443", "203.0.113.27:44212", "42.8", "201", "53", "310.4", "74.1"},
		{"e59343a41ed9", "Reverse WSS", "6016", "203.0.113.45:34271", "-", "-", "-", "-", "-"},
		{"7c11f90a2b55", "Reverse gRPC", "7001, 7002, 7003", "203.0.113.101:52308", "12.1", "37", "44", "95.2", "14.0"},
		{"9f22e011c688", "Reverse KCP", "9001", "Cloudflare:443", "9.8", "-", "58", "22.4", "6.1"},
	} {
		r := record{Name: "revlink-v42-bridge-" + it.name, Kind: "Iran " + it.ports, Transport: it.route, Endpoint: it.peer, Entry: true}
		if i == 1 {
			r.Wire = "https"
		}
		r.Reverse = strings.HasPrefix(it.route, "Reverse")
		p := panelData(r, "ActiveState=active UnitFileState=enabled", "")
		p.mem, p.streams, p.rtt, p.down, p.up = it.mem, it.live, it.rtt, it.down, it.up
		if i == 3 {
			p.state = "inactive"
			p.boot = "disabled"
		}
		list = append(list, p)
	}
	return list
}
func panelPreview() error {
	demo = true
	list := demoPanelRows()
	if len(os.Args) > 2 && os.Args[2] == "list" {
		for i := 7; i <= 16; i++ {
			r := record{
				Name:      fmt.Sprintf("revlink-v42-bridge-%012x", i),
				Kind:      fmt.Sprintf("Iran %d", 6000+i),
				Transport: "Balancer",
				Endpoint:  fmt.Sprintf("198.51.100.%d:%d", i, 31000+i),
				Entry:     true,
			}
			p := panelData(r, "ActiveState=active UnitFileState=enabled", "")
			if i == 8 || i == 13 || i == 15 {
				p.state = "inactive"
				p.boot = "disabled"
			}
			list = append(list, p)
		}
	}
	sc := bufio.NewScanner(os.Stdin)
	i := 0
	m := &menuReader{input: sc}
	if len(os.Args) > 2 && (os.Args[2] == "sni" || os.Args[2] == "sni-live") {
		i = 2

		if e := m.sniMenu(list[1].rec, true); e != nil {
			return e
		}
		os.Args[2] = "sni"
	}
	if len(os.Args) > 2 && os.Args[2] == "results" {
		i = 1
		if e := m.demoRetest(&list[0], true); e != nil {
			return e
		}
	}
	if len(os.Args) > 2 && os.Args[2] == "retest" {
		i = 1
	}

	for {
		if i == 0 {
			panelHome(list)
		} else {
			panelDetail(list[i-1])
		}
		fmt.Print("  > ")
		if !sc.Scan() {
			return nil
		}
		s := strings.TrimSpace(sc.Text())
		if s == "q" || s == "0" && i == 0 {
			return nil
		}
		if s == "x" && i > 0 {
			answer, err := m.read("  Type delete to confirm " + list[i-1].rec.Name + ".service or Enter to cancel: ")
			if err != nil {
				return nil
			}
			if answer == "delete" {
				list = append(list[:i-1], list[i:]...)
				i = 0
			}
			continue
		}
		if s == "h" && i > 0 {
			if e := m.sniMenu(list[i-1].rec, true); e != nil {
				return e
			}
			continue
		}
		if s == "a" && i > 0 && !list[i-1].rec.Reverse {
			header("Direct access")
			for _, port := range strings.Split(list[i-1].ports, ",") {
				fmt.Println("  TCP " + strings.TrimSpace(port) + "   " + lime("OK") + "   /   simulated")
			}
			if _, err := m.read("  Enter to return "); err != nil {
				return nil
			}
			continue
		}
		if s == "t" && i > 0 && list[i-1].state == "active" {
			if e := m.demoRetest(&list[i-1]); e != nil {
				return e
			}
			continue
		}
		if s == "0" {
			i = 0
			continue
		}
		if n, e := strconv.Atoi(s); e == nil && n > 0 && n <= len(list) {
			i = n
			continue
		}
		fmt.Println("  Preview only. Enter a tunnel number, or use t, x, 0 or q.")
	}
}
