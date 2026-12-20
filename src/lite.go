package main

import "os"

func (p pair) ticks(t byte) byte {
	if p.light {
		return liteTick
	}
	return t
}
func protectActive() bool {
	switch os.Getenv("REVLINK_TEST") {
	case "light":
		return true
	case "full":
		return false
	}
	items, e := records()
	if e != nil {
		return true
	}
	for _, r := range items {
		if r.Entry || r.Role == "bridge" {
			switch serviceStatus(r.Name + ".service") {
			case "inactive", "failed":
			default:
				return true
			}
		}
	}
	return false
}
