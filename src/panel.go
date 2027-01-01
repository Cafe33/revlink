package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type panelRow struct {
	rec                                                                 record
	short, role, ports, route, state, boot, mem, streams, rtt, down, up string
}

func cleanPanel(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 32 || r > 126 {
			return '?'
		}
		return r
	}, s)
}
func clipPanel(s string, n int) string {
	s = cleanPanel(s)
	if len(s) > n {
		return s[:n-1] + "~"
	}
	return s
}
func panelData(r record, meta, stats string) panelRow {
	role, ports, _ := strings.Cut(r.Kind, " ")
	if ports == "" {
		ports = "-"
	}
	name := r.Name
	if len(name) > 8 {
		name = name[len(name)-8:]
	}
	p := panelRow{r, name, role, ports, r.Transport, "unknown", "-", "-", "-", "-", "-", "-"}
	for _, v := range strings.Fields(meta) {
		k, s, _ := strings.Cut(v, "=")
		switch k {
		case "ActiveState":
			p.state = s
		case "UnitFileState":
			p.boot = s
		case "MemoryCurrent":
			if n, e := strconv.ParseUint(s, 10, 64); e == nil {
				p.mem = fmt.Sprintf("%.1f", float64(n)/1048576)
			}
		}
	}
	if p.state == "active" {
		for _, line := range strings.Split(stats, "\n") {
			if r.Transport == "Balancer" && !strings.Contains(line, "Resources active=") {
				continue
			}
			for _, v := range strings.Fields(line) {
				k, s, ok := strings.Cut(v, "=")
				if !ok {
					continue
				}
				if _, err := strconv.ParseFloat(s, 64); err != nil {
					continue
				}
				switch k {
				case "in_progress", "active":
					p.streams = s
				case "down_mbps":
					p.down = s
				case "up_mbps":
					p.up = s
				case "last_rtt_ms":
					if s != "0.00" {
						p.rtt = s
					}
				}
			}
		}
	}
	return p
}
func panelQuery(bin string, args ...string) string {
	ctx, stop := context.WithTimeout(context.Background(), 2*time.Second)
	defer stop()
	data, _ := exec.CommandContext(ctx, bin, args...).Output()
	return string(data)
}
func readPanelRow(r record) panelRow {
	unit := r.Name + ".service"
	meta := panelQuery("systemctl", "show", unit, "-p", "ActiveState,UnitFileState,MemoryCurrent,InvocationID")
	var stats string
	for _, s := range strings.Fields(meta) {
		if id, ok := strings.CutPrefix(s, "InvocationID="); ok && len(id) == 32 && strings.Contains(meta, "ActiveState=active") {
			stats = panelQuery("journalctl", "_SYSTEMD_INVOCATION_ID="+id, "--since", "45 seconds ago", "-n", "48", "-o", "cat", "--no-pager")
		}
	}
	return panelData(displayState(r), meta, stats)
}
func panelState(s string) string {
	switch s {
	case "active":
		return lime("● up       ")
	case "inactive":
		return muted("○ stopped  ")
	case "failed":
		return paint("1;91", "× failed   ")
	}
	return gold(fmt.Sprintf("%-11s", clipPanel(s, 11)))
}
func barPanel()                      { fmt.Println(muted("  " + strings.Repeat("─", 72))) }
func panelKey(k, name string) string { return aqua("["+k+"]") + " " + name }
func panelStart() {
	if tty {
		fmt.Print("\x1b[2J\x1b[H")
	}
	fmt.Println()
	for i, s := range []string{"█▀█ █▀▀ █ █ █   █ █▄ █ █▄▀", "█▀▄ █▀  ▀▄▀ █   █ █ ▀█ █▀▄", "▀ ▀ ▀▀▀  ▀  ▀▀▀ ▀ ▀  ▀ ▀ ▀"} {
		tag := []string{paint("1;97", "RevLink   /   4.6.2-exp5"), muted("github.com/Cafe33/revlink"), aqua("TUNNEL MANAGER")}[i]
		if demo && i == 2 {
			tag = gold("DEMO   /   SAMPLE DATA")
		}
		fmt.Println("  " + aqua([]string{"╭─╮", "├─┤", "╰─╯"}[i]) + "  " + paint("1;97", s) + "        " + tag)
	}
	barPanel()
}
func tunnelNumber(n int) string { return fmt.Sprintf("%-4s", fmt.Sprintf("[%d]", n)) }
func panelHome(rows []panelRow) {
	panelStart()
	up := 0
	for _, p := range rows {
		if p.state == "active" {
			up++
		}
	}
	fmt.Printf("  %-41s %s\n\n", "Tunnels", lime(fmt.Sprintf("%d online", up))+muted(fmt.Sprintf("   /   %d total", len(rows))))
	idWidth := len(tunnelNumber(len(rows)))
	const portsWidth, peerWidth, routeWidth, roleWidth = 17, 22, 16, 6
	fmt.Printf("%s\n", muted(fmt.Sprintf("  %-*s %-*s %-*s %-*s %-*s %s",
		idWidth, "#", portsWidth, "PORTS", peerWidth, "PEER", routeWidth, "ROUTE", roleWidth, "ROLE", "STATE")))
	barPanel()
	for i, p := range rows {
		endpoint := strings.TrimPrefix(strings.TrimPrefix(p.rec.Endpoint, "Peer: "), "paired ")
		if endpoint == "" {
			endpoint = "-"
		}
		fmt.Printf("  %s %s %-*s %-*s %-*s %s\n",
			aqua(fmt.Sprintf("%-*s", idWidth, strings.TrimSpace(tunnelNumber(i+1)))),
			paint("1;97", fmt.Sprintf("%-*s", portsWidth, clipPanel(strings.ReplaceAll(p.ports, " ", ""), portsWidth))),
			peerWidth, clipPanel(endpoint, peerWidth),
			routeWidth, clipPanel(p.route, routeWidth),
			roleWidth, clipPanel(p.role, roleWidth), strings.TrimRight(panelState(p.state), " "))
	}
	if len(rows) == 0 {
		fmt.Println("  No tunnels yet. Use [n] to create one.")
	}
	barPanel()
	fmt.Println("  " + panelKey("#", "Open") + "   " + panelKey("n", "New") + "   " + panelKey("m", "Monitor") + "   " + panelKey("c", "Classic menu") + "   " + panelKey("q", "Quit"))
	fmt.Println("  " + panelKey("u", "Update") + "   " + panelKey("r", "Choose role") + muted("   /   Enter to refresh"))
}
func panelPair(a, b string) {
	fmt.Printf("  %s%s\n", panelKey(a[:1], fmt.Sprintf("%-31s", a[1:])), panelKey(b[:1], b[1:]))
}
func panelSNI(root string, r record) string {
	if r.Wire != "balance" {
		return sniLabel(r.Hostname)
	}
	members, err := sniMembers(filepath.Join(root, r.Name))
	if err != nil {
		return "Unavailable"
	}
	var names []string
	for i, member := range members {
		if member.Name != "" {
			names = append(names, fmt.Sprintf("%d: %s", i+1, cleanPanel(member.Name)))
		}
	}
	if len(names) == 0 {
		return sniLabel("")
	}
	return strings.Join(names, "\n")
}

func panelDetail(p panelRow) {
	panelStart()
	fmt.Printf("  %s  %s   %s\n", paint("1;97", p.short), panelState(p.state), clipPanel(p.rec.Name, 45))
	fmt.Printf("  %-10s%-26s%-12s%s\n", "Role", clipPanel(p.role, 25), "Boot", clipPanel(p.boot, 21))
	fmt.Printf("  %-10s%-26s%-12s%s\n", "Route", clipPanel(p.route, 25), "RAM MiB", p.mem)
	fmt.Printf("  %-10s%-26s%-12s%s\n", "Streams", p.streams, "RTT ms", p.rtt)
	fmt.Printf("  %-10s%-26s%-12s%s\n", "Down Mbps", p.down, "Up Mbps", p.up)
	fmt.Println("  Ports     " + clipPanel(p.ports, 60))
	if strings.HasPrefix(p.rec.Endpoint, "Peer: ") {
		fmt.Println("  Peer      " + aqua(strings.TrimPrefix(p.rec.Endpoint, "Peer: ")))
	} else {
		fmt.Println("  Endpoint  " + clipPanel(p.rec.Endpoint, 60))
	}
	barPanel()
	fmt.Println("  " + paint("1;97", "OBSERVE                            SERVICE"))
	panelPair("lRecent logs", "rRestart")
	service := "sStart"
	if p.state == "active" {
		service = "sStop"
	}
	panelPair("dService status", service)
	speed := "vSpeed test"
	if !p.rec.Entry {
		speed = "vSpeed test (Iran only)"
	}
	panelPair(speed, "eToggle boot")
	if p.rec.Entry {
		panelPair("mMonitor", "pManage ports")
	} else {
		panelPair("mMonitor", "pPort approvals")
	}
	if p.rec.Entry && p.state == "active" && (!p.rec.Reverse || p.rec.Wire == "balance") {
		fmt.Println("  " + panelKey("a", "Check direct ports") + "                " + muted("TCP connect only"))
	}
	if p.rec.Entry && p.state == "active" {
		if validMode(p.rec.Wire) || p.rec.Wire == "balance" {
			names := strings.Split(panelSNI(stateRoot, p.rec), "\n")
			fmt.Println("  " + panelKey("h", "SNI settings") + "                      " + muted(names[0]))
			for _, name := range names[1:] {
				fmt.Printf("  %38s%s\n", "", muted(name))
			}
		}
		if p.state == "active" {
			fmt.Println("  " + panelKey("w", "Switch protocol / test one route"))
		}
		fmt.Println("  " + panelKey("t", "Test & replace active tunnel") + "          " + muted("Keep customer ports"))
		fmt.Println("  " + panelKey("f", "Recover with fresh Kharej code"))
	}
	if p.rec.Entry && p.rec.Wire == "balance" && (p.state == "inactive" || p.state == "failed") {
		fmt.Println("  " + panelKey("b", "Replace active tunnel with this entry"))
	}
	if p.rec.Entry {
		fmt.Println("  " + panelKey("i", "Change Kharej IP") + "                   " + muted("Same Kharej server, new address"))
	} else {
		fmt.Println("  " + panelKey("t", "Show pairing code again") + "            " + muted("No need to delete the tunnel"))
	}
	barPanel()
	fmt.Println("  " + panelKey("0", "Back") + "    " + muted("Enter to refresh") + "                  " + paint("1;91", "[x] Delete"))
}
func (m *menuReader) inspectPanel(r record) error {
	for {
		r = withCurrentPorts(r)
		p := readPanelRow(r)
		panelDetail(p)
		k, e := m.read("  > ")
		if e != nil {
			return e
		}
		k = strings.ToLower(k)
		unit := r.Name + ".service"
		switch k {
		case "0", "q":
			return nil
		case "":
			continue
		case "l":
			e = systemPanelLog(unit)
		case "d":
			e = system("--no-pager", "status", unit)
		case "p":
			fmt.Println("  Ports  " + cleanPanel(p.ports))
			e = m.editPorts(p.rec)
		case "m":
			e = m.liveHealth()
			if e == nil {
				continue
			}
		case "a":
			if r.Entry && p.state == "active" {
				e = auditDirect(r)
			}
		case "h":
			if p.state != "active" {
				e = errors.New("start the tunnel first")
				break
			}
			var next string
			e = m.sniMenu(r, false, &next)
			if next != "" {
				updated, err := readRecord(stateRoot, next)
				if err != nil {
					return errors.Join(e, err)
				}
				r = updated
			}
			if e == nil {
				continue
			}
		case "w":
			if r.Entry {
				return m.switchProtocol(r)
			}
			continue
		case "t":
			if !r.Entry {
				e = m.kharejCode(r)
				break
			}
			return m.retest(r)
		case "f":
			return m.joinWith(&r)
		case "b":
			e = m.replaceSaved(r)
		case "i":
			if !r.Entry {
				e = errors.New("run this on the Iran server")
			} else {
				e = m.changeKharejIP(r)
			}
		case "v":
			if !r.Entry || p.state != "active" {
				e = errors.New("run this on an active Iran entry")
			} else {
				e = m.speedFor(r)
			}
		case "r", "s", "e", "x":
			action := map[string]string{"r": "restart", "s": "start", "e": "enable", "x": "delete"}[k]
			if k == "s" && p.state == "active" {
				action = "stop"
			}
			if k == "e" && p.boot == "enabled" {
				action = "disable"
			}
			answer, err := m.read("  Type " + action + " to confirm " + unit + " or Enter to cancel: ")
			if err != nil {
				return err
			}
			if answer != action {
				continue
			}
			if k == "x" {
				return removeUnit(r.Name)
			}
			if action == "start" && r.Entry {
				e = checkCustomerPorts(r)
				if e != nil {
					break
				}
			}
			e = system(action, unit)
		default:
			fmt.Println("  Choose a listed key.")
		}
		if e != nil {
			fmt.Println("  ", e)
		}
		if _, err := m.read("  Enter to return "); err != nil {
			return err
		}
	}
}
func systemPanelLog(unit string) error {
	c := exec.Command("journalctl", "--no-pager", "-u", unit, "-n", "30")
	c.Stdout = os.Stdout
	c.Stderr = os.Stderr
	return c.Run()
}
func (m *menuReader) dashboard() error {
	for {
		list, err := records()
		if err != nil {
			return err
		}
		rows := make([]panelRow, len(list))
		for i, r := range list {
			rows[i] = readPanelRow(r)
		}
		panelHome(rows)
		fmt.Println("  " + panelKey("F", "Speed test: "+m.testProfile()) + muted("    Switch Auto / Quick / Full"))
		k, e := m.read("  > ")
		if e == io.EOF {
			return nil
		}
		if e != nil {
			return e
		}
		switch strings.ToLower(k) {
		case "q", "0":
			return nil
		case "":
			continue
		case "c":
			return classicMenu(m)
		case "f":
			m.toggleProfile()
			continue
		case "u":
			ok, err := m.confirmUpdate()
			if err != nil || !ok {
				continue
			}
			e = updatePanel()
			if e == nil {
				return nil
			}
		case "n", "r":
			i := savedRole(list)
			if i == 0 || strings.EqualFold(k, "r") {
				i, e = m.choice("This server", "Kharej - generate code", "Iran - paste code", "Back")
			} else {
				fmt.Println("  Detected role / " + []string{"", "Kharej", "Iran"}[i])
			}
			if e == nil && i == 1 {
				e = m.createUnified()
			} else if e == nil && i == 2 {
				e = m.joinAgent()
			} else if i == 3 {
				continue
			}
		case "m":
			e = m.liveHealth()
			if e == nil {
				continue
			}
		default:
			i, _ := strconv.Atoi(k)
			if i > 0 && i <= len(list) {
				e = m.inspectPanel(list[i-1])
				if e == nil {
					continue
				}
			} else {
				e = errors.New("choose a tunnel number or a listed key")
			}
		}
		if m.finished {
			m.finished = false
			continue
		}
		if m.eof {
			return nil
		}
		if e != nil {
			fmt.Println("  ", e)
		}
		if _, e = m.read("  Enter to return "); e != nil {
			return nil
		}
	}
}
