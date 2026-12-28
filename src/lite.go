package main

import "os"

func (p pair) ticks(t byte) byte {
	if p.profile == "Guard" {
		return 2
	}
	if p.profile == "16quick" {
		return 71
	}
	if p.profile == "16full" {
		return 72
	}
	if (p.profile == "Quick") && (t == 10 || t == 20) {
		return 4
	}
	if p.light {
		return liteTick
	}
	if p.profile != "Full" && os.Getenv("REVLINK_TEST") == "sustain" && (t == 10 || t == 20) {
		return 60
	}
	return t
}
func lightRequested() bool { return os.Getenv("REVLINK_TEST") == "light" }

func (m *menuReader) testProfile() string {
	if m.profile != "" {
		return m.profile
	}
	switch os.Getenv("REVLINK_TEST") {
	case "light":
		return "Light"
	case "full":
		return "Full"
	case "sustain":
		return "Sustained"
	}
	return "Quick"
}
func (m *menuReader) toggleProfile() {
	if m.testProfile() == "Quick" {
		m.profile = "Full"
	} else {
		m.profile = "Quick"
	}
}

// Only older cloud-only codes without an embedded host require manual input.
func (m *menuReader) pairDomain(p *pair) (string, error) {
	if !p.cloud() {
		return p.FallbackHost, nil
	}
	if p.IP != "" {
		return p.IP, nil
	}
	for {
		raw, e := m.read("  Legacy Cloudflare hostname > ")
		if e != nil {
			return "", e
		}
		n, e := domain(raw)
		if e == nil {
			p.IP = n
			return n, nil
		}
	}
}
