package main

import (
	"encoding/json"
	"net"
	"path/filepath"
)

// Use the first configured route for a balancer. This is not a live socket lookup.
func iranPeer(root string, s selection) string {
	route := s
	if s.Mode == "balance" && len(s.Group) > 0 {
		route = s.Group[0]
	}
	if cloudMode(route.Mode) && route.SNI != "" {
		if n, err := domain(route.SNI); err == nil && n != "" {
			return cleanPanel(n)
		}
	}
	var p struct{ Iran string }
	if json.Unmarshal([]byte(readText(filepath.Join(root, "pair.json"))), &p) == nil && net.ParseIP(p.Iran) != nil {
		return p.Iran
	}
	if !cloudMode(route.Mode) && net.ParseIP(s.Peer) != nil {
		return s.Peer
	}
	return "unknown"
}
