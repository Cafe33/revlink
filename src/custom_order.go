package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

func orderedPicks(rows []sample, raw string) ([]sample, error) {
	parts := strings.Split(strings.NewReplacer("،", ",", "۰", "0", "۱", "1", "۲", "2", "۳", "3", "۴", "4", "۵", "5", "۶", "6", "۷", "7", "۸", "8", "۹", "9").Replace(raw), ",")
	if len(parts) < 2 || len(parts) > 3 {
		return nil, errors.New("Choose 2 or 3 routes, e.g. 4,1,7")
	}
	var picks []sample
	seen := map[int]bool{}
	for _, v := range parts {
		i, e := strconv.Atoi(strings.TrimSpace(v))
		if e != nil || i < 1 || i > len(rows) {
			return nil, fmt.Errorf("Use route IDs from 1 to %d", len(rows))
		}
		if seen[i] {
			return nil, fmt.Errorf("Route %d appears twice", i)
		}
		seen[i] = true
		picks = append(picks, rows[i-1])
	}
	if len(groupOptions(picks)) != len(picks) {
		return nil, errors.New("Use one native tunnel and one route per Cloudflare port at most")
	}
	return picks, nil
}
func (m *menuReader) customOrder(rows []sample) ([]sample, error) {
edit:
	for {
		fmt.Println(aqua("  CUSTOM ORDER") + "   Primary > Backup 1 > Backup 2 (optional)")
		raw, e := m.read("  IDs e.g. 4,1,7   /   0 back   > ")
		if e != nil || raw == "0" || raw == "" {
			return nil, e
		}
		picks, e := orderedPicks(rows, raw)
		if e != nil {
			fmt.Println(gold("  " + e.Error()))
			continue
		}
		header("Custom balancer")
		fmt.Println(muted("  PRIORITY    ROUTE                    RTT ms    DOWN Mbps   UP Mbps"))
		for j, x := range picks {
			role := []string{"Primary", "Backup 1", "Backup 2"}[j]
			line := fmt.Sprintf("  %-10s  %-23s %7.1f %11.1f %9.1f", role, pretty(x), x.RTT, x.Down, x.Up)
			if j == 0 {
				line = lime(line)
			}
			fmt.Println(line)
		}
		barPanel()
		for {
			ans, e := m.read("  [1] Use this order   [2] Edit   [0] Back   > ")
			if e != nil || ans == "0" {
				return nil, e
			}
			if ans == "1" {
				return picks, nil
			}
			if ans == "2" {
				continue edit
			}
		}
	}
}
