package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type fwKey struct{}
type firewall struct {
	root, backend string
	run           func(string, ...string) (string, error)
}
type rule struct {
	Backend, Source, Proto string
	Port, End              int
}

func command(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	b, e := cmd.CombinedOutput()
	return strings.TrimSpace(string(b)), e
}
func withFirewall(ctx context.Context, root string) context.Context {
	if e := cleanRules(root); e != nil {
		log.Print("previous firewall cleanup: ", e)
	}
	backend := ""
	if _, e := command("firewall-cmd", "--state"); e == nil {
		backend = "firewalld"
	} else if out, e := command("nft", "list", "chain", "inet", "filter", "input"); e == nil && strings.Contains(out, "hook input") {
		backend = "nft"
	} else if _, e := exec.LookPath("iptables"); e == nil {
		backend = "iptables"
	}
	if backend == "" {
		log.Print("No supported firewall backend detected. Check host and provider ACLs manually.")
	}
	return context.WithValue(ctx, fwKey{}, firewall{root, backend, command})
}
func (f firewall) apply(r rule, add bool) (bool, error) {
	ip, e := netip.ParseAddr(r.Source)
	tag := filepath.Base(f.root)
	if !unitID.MatchString(tag) || e != nil || !ip.Is4() || !ip.IsGlobalUnicast() && !ip.IsLinkLocalUnicast() || r.Port < 10000 || r.End > 65535 || r.End < r.Port || r.End > r.Port+2 || (r.Proto != "tcp" && r.Proto != "udp") {
		return false, errors.New("invalid managed firewall rule")
	}
	port := strconv.Itoa(r.Port)
	if r.End != r.Port {
		port += "-" + strconv.Itoa(r.End)
	}
	tag += "-" + r.Proto + "-" + strconv.Itoa(r.Port)
	var out string
	switch r.Backend {
	case "firewalld":
		rich := fmt.Sprintf("rule family=\"ipv4\" priority=\"-100\" source address=\"%s/32\" port port=\"%s\" protocol=\"%s\" accept", ip, port, r.Proto)
		out, e = f.run("firewall-cmd", "--query-rich-rule="+rich)
		if out != "no" && out != "yes" {
			return false, fmt.Errorf("firewalld query: %s %v", out, e)
		}
		if (out == "yes") == add {
			return false, nil
		}
		action := "--remove-rich-rule="
		if add {
			action = "--add-rich-rule="
		}
		out, e = f.run("firewall-cmd", action+rich)
	case "iptables":
		args := []string{"INPUT", "-s", ip.String() + "/32", "-p", r.Proto, "--dport", strings.ReplaceAll(port, "-", ":"), "-m", "comment", "--comment", tag, "-j", "ACCEPT"}
		call := func(action string) (string, error) {
			return f.run("iptables", append([]string{"-w", "2", action}, args...)...)
		}
		out, e = call("-C")
		if e == nil && add {
			return false, nil
		}
		if e != nil && !add {
			if strings.Contains(out, "Bad rule") || strings.Contains(out, "matching rule") {
				return false, nil
			}
			return false, fmt.Errorf("iptables query: %s %v", out, e)
		}
		if add {
			out, e = call("-I")
		} else {
			out, e = call("-D")
		}
	case "nft":
		out, e = f.run("nft", "-a", "list", "chain", "inet", "filter", "input")
		if e != nil {
			return false, fmt.Errorf("nft query: %s %v", out, e)
		}
		handle := ""
		for _, line := range strings.Split(out, "\n") {
			if strings.Contains(line, "comment \""+tag+"\"") {
				_, v, ok := strings.Cut(line, "# handle ")
				if ok {
					if _, err := strconv.ParseUint(strings.TrimSpace(v), 10, 64); err == nil {
						handle = strings.TrimSpace(v)
					}
				}
			}
		}
		if (handle != "") == add {
			return false, nil
		}
		if add {
			out, e = f.run("nft", "insert", "rule", "inet", "filter", "input", "ip", "saddr", ip.String(), r.Proto, "dport", port, "accept", "comment", "\""+tag+"\"")
		} else {
			out, e = f.run("nft", "delete", "rule", "inet", "filter", "input", "handle", handle)
		}
	default:
		return false, errors.New("unsupported firewall")
	}
	if e != nil {
		return false, fmt.Errorf("%s: %s %w", r.Backend, out, e)
	}
	return true, nil
}
func (f firewall) release(path string, r rule) error {
	if _, e := f.apply(r, false); e != nil {
		return e
	}
	return os.Remove(path)
}
func cleanRules(root string) error {
	paths, e := filepath.Glob(filepath.Join(root, "firewall-*.json"))
	if e != nil {
		return e
	}
	f := firewall{root: root, run: command}
	var errs []error
	for _, path := range paths {
		var r rule
		if e = json.Unmarshal([]byte(readText(path)), &r); e == nil {
			e = f.release(path, r)
		}
		if e != nil {
			errs = append(errs, e)
		}
	}
	return errors.Join(errs...)
}
func permit(ctx context.Context, p pair, mode string) func() {
	noop := func() {}
	f, ok := ctx.Value(fwKey{}).(firewall)
	if !ok || !p.Split || f.backend == "" || cloudMode(mode) || !p.validSplit() {
		return noop
	}
	port := p.port(mode, false)
	r := rule{f.backend, p.Iran, "tcp", port, port}
	if nativeLink(mode) {
		_, r.Source, _, _ = greEnds(p.Pin)
	}
	if isKCP(mode) {
		r.Proto = "udp"
	}
	if mode == "udp-hop" {
		r.End += 2
	}
	path := filepath.Join(f.root, fmt.Sprintf("firewall-%d.json", port))
	added, e := f.apply(r, true)
	if e != nil {
		log.Printf("Firewall warning %s %d: %v", mode, port, e)
		return noop
	}
	if !added {
		return noop
	}
	if e = persist(path, r); e != nil {
		_, err := f.apply(r, false)
		log.Print("firewall state: ", e, " rollback: ", err)
		return noop
	}
	log.Printf("Firewall %s: allowed %s from %s on %d-%d", r.Backend, r.Proto, r.Source, port, r.End)
	return sync.OnceFunc(func() {
		if e := f.release(path, r); e != nil {
			log.Print("firewall cleanup: ", e)
		}
	})
}
