package main

import (
	"encoding/json"
	"net"
	"path/filepath"
	"strings"
)

func iranPeer(root string, s selection) string {
	var p struct{ Iran, IP string }
	_ = json.Unmarshal([]byte(readText(filepath.Join(root, "pair.json"))), &p)
	ip := p.Iran
	if net.ParseIP(ip) == nil {
		if !cloudMode(s.Mode) {
			ip = s.Peer
		}
	}
	if net.ParseIP(ip) == nil {
		ip = ""
	}
	name := strings.TrimSpace(readText(filepath.Join(root, "iran-host")))
	if name != "" {
		if n, e := domain(name); e == nil {
			name = n
		} else {
			name = ""
		}
	}
	parts := []string{}
	if net.ParseIP(p.IP) != nil {
		parts = append(parts, "Kharej "+p.IP)
	}
	if name != "" {
		parts = append(parts, "Iran "+name)
	}
	if ip != "" {
		parts = append(parts, "Iran "+ip)
	}
	seen := map[string]bool{}
	for _, v := range append([]selection{s}, s.Group...) {
		if cloudMode(v.Mode) && v.SNI != "" {
			if n, e := domain(v.SNI); e == nil {
				side := "Kharej"
				if v.Reverse {
					side = "Iran"
				}
				item := "CF " + side + " " + n
				if !seen[item] {
					parts = append([]string{item}, parts...)
					seen[item] = true
				}
			}
		}
	}
	if len(parts) == 0 {
		return "unknown"
	}
	return cleanPanel(strings.Join(parts, " | "))
}
