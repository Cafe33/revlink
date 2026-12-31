package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

func layoutTitle(title, role string) {
	if tty {
		fmt.Print("\x1b[2J\x1b[H")
	}
	fmt.Println("  " + aqua("REVLINK") + muted(" / "+fmt.Sprintf("%-48s", title)+"ROLE  ") + role)
	line()
}
func field18(k, v string) {
	for len(v) > 0 {
		n := min(54, len(v))
		if len(v) > n {
			if i := strings.LastIndex(v[:n], ","); i >= 0 {
				n = i + 1
			}
		}
		fmt.Printf("  %s%s\n", muted(fmt.Sprintf("%-18s", k)), v[:n])
		k = ""
		v = v[n:]
	}
}
func pairCard(p pair) {
	layoutTitle("NEW TUNNEL", "Kharej")
	fmt.Println("  Pairing" + strings.Repeat(" ", 45) + gold("* WAITING FOR IRAN"))
	fmt.Printf("\n  %s%-22s%s%s\n", muted("Kharej IPv4       "), p.IP, muted("Iran IPv4     "), p.Iran)
	if p.FallbackHost != "" {
		field18("Kharej CF", fmt.Sprintf("%s:%d", p.FallbackHost, p.FallbackPort))
	}
	field18("Iran CDN", p.IranCF)
	if p.IranCDN2 != "" {
		field18("Iran CDN 2", p.IranCDN2)
	}
	line()
	fmt.Println(muted("  CONTROL TCP             ROUTES TCP / UDP          UDP HOP"))
	fmt.Printf("  %-24d%-26s%d - %d\n", p.Base, fmt.Sprintf("%d - %d", p.Base+1, p.Base+3), p.Base+2, p.Base+4)
	line()
	fmt.Println("  " + aqua("PRIVATE CODE") + strings.Repeat(" ", 27) + muted("Expires  ") + gold(time.Unix(p.Until, 0).UTC().Format("02 Jan 2006  15:04 UTC")))
	fmt.Println(muted("  Copy the full line below and paste it on the Iran server."))
	fmt.Println()
	fmt.Println(gold(p.encode()))
	fmt.Println()
}
func fullRoute(r sample) string {
	if len(r.Picks) > 0 {
		return "Balancer"
	}
	if cloudMode(r.Mode) && r.Edge > 0 {
		return fmt.Sprintf("%s %s :%d", direction(r.Reverse), label(r.Mode), r.Edge)
	}
	return direction(r.Reverse) + " " + routeLabel45(r)
}
func routeFooter(rows, rank, group []sample) {
	line()
	if len(rank) > 0 {
		fmt.Println("  " + aqua("TOP 3") + muted("                                Latency in ms  /  Speed in Mbps"))
		fmt.Println(muted(fmt.Sprintf("  %-7s%-5s%-23s%7s%8s%10s%10s", "RANK", "ID", "ROUTE", "RTT", "JITTER", "DOWN", "UP")))
		for i, r := range rank[:min(3, len(rank))] {
			key := strconv.Itoa(i + 1)
			if i == 0 {
				key = "BEST"
			}
			s := fmt.Sprintf("  %-7s%-5d%-23s%7.1f%8.1f%10.1f%10.1f", key, id45(rows, r), fullRoute(r), r.RTT, r.Jitter, r.Down, r.Up)
			if i == 0 {
				s = lime(s)
			}
			fmt.Println(s)
			if v := r.parallel; v != nil {
				fmt.Printf("              %d streams  %s  DL %.2f  UP %.2f MB/s\n", v.streams, v.loadText(), v.dl/8, v.ul/8)
			}
		}
		line()
	}
	if len(group) >= 2 {
		var ids []string
		for _, x := range group {
			ids = append(ids, strconv.Itoa(id45(rows, x)))
		}
		fmt.Println("  " + gold(fmt.Sprintf("[%d]", len(rows)+1)) + "  Balancer   " + fmt.Sprintf("%-24s", strings.Join(ids, " > ")) + paint("1;95", fmt.Sprintf("[%d]", len(rows)+2)) + "  Custom order")
	}
	fmt.Println("  " + aqua("[D]") + "   Details                          " + aqua("[0]") + "   Back")
}
func customerCard(s sample) {
	line()
	fmt.Println("  " + aqua("CUSTOMER PORTS") + "    " + fullRoute(s))
	if len(s.Picks) > 0 {
		for i, x := range s.Picks {
			fmt.Printf("  %d   %s\n", i+1, fullRoute(x))
		}
	}
	fmt.Println(muted("  Public TCP on Iran. Enter one or more ports, e.g. 6000,6001"))
	fmt.Println(gold("  Restrict admin ports by firewall."))
}
func connectedCard(p pair, s sample, ports []int, status string) {
	line()
	if status == "active" {
		fmt.Println("  " + lime("CONNECTED") + "         " + fmt.Sprintf("%-30s", fullRoute(s)) + muted("Service  ") + lime(status))
	} else {
		field18("Service", status)
	}
	field18("Customer TCP", formatPorts(ports))
	if cloudMode(s.Mode) {
		if s.Edge > 0 {
			field18("Origin HTTPS", strconv.Itoa(s.Edge))
		} else if p.cloud() {
			field18("Origin HTTPS", strconv.Itoa(p.Base))
		}
		if s.Reverse {
			field18("Iran CDN", s.Name)
		} else {
			field18("Kharej CF", s.Name)
		}
	} else if len(s.Picks) == 0 {
		field18("Kharej", p.IP)
	}
}
func (m *menuReader) finish18(unit string) error {
	for {
		line()
		key, e := m.read("  " + aqua("[D]") + " Service details     " + aqua("[L]") + " Logs               " + aqua("[Enter]") + " Dashboard\n  > ")
		if e != nil {
			return e
		}
		switch strings.ToLower(key) {
		case "", "0":
			m.finished = true
			return nil
		case "d":
			field18("Unit", unit)
			field18("State", serviceStatus(unit))
			fmt.Println(muted("  Check provider ACLs and host firewall rules in the journal."))
			fmt.Println(muted("  ICMP + TLS requires root or CAP_NET_RAW and peer echo."))
		case "l":
			if err := systemPanelLog(unit); err != nil {
				fmt.Println(err)
			}
		default:
			fmt.Println(gold("  Choose D, L or Enter."))
		}
	}
}
