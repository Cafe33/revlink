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
	} else if out, e := command("ufw", "status"); e == nil && strings.HasPrefix(out, "Status: active") {
		if _, err := exec.LookPath("iptables"); err == nil {
			backend = "iptables"
		}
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
	source := ip.String() + "/32"
	cloud := false
	if r.Port == r.End && r.Proto == "tcp" && allowedEdge("cf-ws", strconv.Itoa(r.Port)) {
		for _, prefix := range reverseNets {
			if prefix.Addr().Is4() && prefix.String() == r.Source {
				cloud = true
				source = r.Source
				break
			}
		}
	}
	tag := filepath.Base(f.root)
	icmpRule := r.Proto == "icmp" && r.Port == 0 && r.End == 0
	customer := strings.HasPrefix(tag, "revlink-v42-bridge-") && r.Source == "0.0.0.0/0" && r.Proto == "tcp" && validPort(r.Port) && r.Port == r.End
	if customer {
		source = r.Source
	}
	target := strings.HasPrefix(tag, "revlink-v42-portal-") && r.Proto == "tcp" && r.Port == r.End && validPort(r.Port) && r.Port != 22 && publicIran(r.Source)
	if !unitID.MatchString(tag) || !customer && !cloud && (e != nil || !ip.Is4() || !ip.IsGlobalUnicast() && !ip.IsLinkLocalUnicast() || !icmpRule && !target && r.Port < 10000) || r.End > 65535 || r.End < r.Port || r.End > r.Port+2 || (r.Proto != "tcp" && r.Proto != "udp" && !icmpRule) {
		return false, errors.New("invalid managed firewall rule")
	}
	port := strconv.Itoa(r.Port)
	if r.End != r.Port {
		port += "-" + strconv.Itoa(r.End)
	}
	tag += "-" + r.Proto + "-" + strconv.Itoa(r.Port)
	if cloud {
		tag += "-" + strings.ReplaceAll(source, "/", "-")
	}
	var out string
	switch r.Backend {
	case "firewalld":
		rich := fmt.Sprintf("rule family=\"ipv4\" priority=\"-100\" source address=\"%s\" port port=\"%s\" protocol=\"%s\" accept", source, port, r.Proto)
		if icmpRule {
			rich = fmt.Sprintf("rule family=\"ipv4\" priority=\"-100\" source address=\"%s\" protocol value=\"icmp\" accept", source)
		}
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
		args := []string{"INPUT", "-s", source, "-p", r.Proto}
		if icmpRule {
			args = append(args, "--icmp-type", "echo-request")
		} else {
			args = append(args, "--dport", strings.ReplaceAll(port, "-", ":"))
		}
		args = append(args, "-m", "comment", "--comment", tag, "-j", "ACCEPT")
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
			if icmpRule {
				out, e = f.run("nft", "insert", "rule", "inet", "filter", "input", "ip", "saddr", strings.TrimSuffix(source, "/32"), "icmp", "type", "echo-request", "accept", "comment", "\""+tag+"\"")
			} else {
				out, e = f.run("nft", "insert", "rule", "inet", "filter", "input", "ip", "saddr", strings.TrimSuffix(source, "/32"), r.Proto, "dport", port, "accept", "comment", "\""+tag+"\"")
			}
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

// Own only exact provider CIDRs on the temporary or selected HTTPS listener.
func permitCloud(ctx context.Context, port int) func() {
	return permitNetworks(ctx, port, edgeNets)
}
func permitNetworks(ctx context.Context, port int, nets []netip.Prefix) func() {
	f, ok := ctx.Value(fwKey{}).(firewall)
	if !ok || f.backend == "" || !allowedEdge("cf-ws", strconv.Itoa(port)) {
		return func() {}
	}
	var undo []func()
	for i, prefix := range nets {
		if ctx.Err() != nil {
			break
		}
		if !prefix.Addr().Is4() {
			continue
		}
		r := rule{f.backend, prefix.String(), "tcp", port, port}
		path := filepath.Join(f.root, fmt.Sprintf("firewall-cf-%d-%d.json", port, i))
		added, e := f.apply(r, true)
		if e != nil {
			log.Printf("Cloudflare firewall %d: %v", port, e)
			break
		}
		if !added {
			continue
		}
		if e = persist(path, r); e != nil {
			_, _ = f.apply(r, false)
			log.Print("Cloudflare rule tracking failed: ", e)
			break
		}
		undo = append(undo, func() {
			if e := f.release(path, r); e != nil {
				log.Print("Cloudflare cleanup: ", e)
			}
		})
	}
	return sync.OnceFunc(func() {
		for _, fn := range undo {
			fn()
		}
	})
}

type permitKey struct {
	root string
	rule rule
}
type permitState struct {
	count int
	path  string
	rule  rule
	f     firewall
}

var (
	permitMu     sync.Mutex
	activePermit = map[permitKey]*permitState{}
)

func permit(ctx context.Context, p pair, mode string) func() {
	noop := func() {}
	f, ok := ctx.Value(fwKey{}).(firewall)
	if !ok || !p.Split || f.backend == "" || cloudMode(mode) || !p.validSplit() {
		return noop
	}
	return permitLink(ctx, p.Iran, p.port(mode, false), mode, p.Pin, false)
}
func permitLink(ctx context.Context, source string, port int, mode, pin string, reverse bool) func() {
	noop := func() {}
	f, ok := ctx.Value(fwKey{}).(firewall)
	if !ok || f.backend == "" || cloudMode(mode) {
		return noop
	}
	r := rule{f.backend, source, "tcp", port, port}
	name := fmt.Sprintf("firewall-%d.json", port)
	if isICMP(mode) {
		r = rule{f.backend, source, "icmp", 0, 0}
		name = "firewall-icmp.json"
	}
	if nativeLink(mode) {
		a, b, _, _ := greEnds(pin)
		r.Source = b
		if reverse {
			r.Source = a
		}
	}
	if isKCP(mode) {
		r.Proto = "udp"
	}
	if mode == "udp-hop" {
		r.End += 2
	}
	// Several active paths can require the same rule (for example a direct
	// and reverse ICMP member in one group, or two ICMP listeners). Keep one
	// kernel rule per process and release it only when the last owner stops.
	key := permitKey{f.root, r}
	permitMu.Lock()
	defer permitMu.Unlock()
	st := activePermit[key]
	if st != nil {
		st.count++
		return onceRelease(key, st)
	}
	path := filepath.Join(f.root, name)
	added, e := f.apply(r, true)
	if e != nil {
		if dst, ok := ctx.Value(targetErrorKey{}).(*error); ok {
			*dst = e
		}
		log.Printf("Firewall warning %s %d: %v", mode, port, e)
		return noop
	}
	if !added {
		return noop
	}
	if e = persist(path, r); e != nil {
		_, err := f.apply(r, false)
		if dst, ok := ctx.Value(targetErrorKey{}).(*error); ok {
			*dst = e
		}
		log.Print("firewall state: ", e, " rollback: ", err)
		return noop
	}
	if isICMP(mode) {
		log.Printf("Firewall %s: allowed icmp echo-request from %s", r.Backend, r.Source)
	} else {
		log.Printf("Firewall %s: allowed %s from %s on %d-%d", r.Backend, r.Proto, r.Source, port, r.End)
	}
	st = &permitState{count: 1, path: path, rule: r, f: f}
	activePermit[key] = st
	return onceRelease(key, st)
}

func onceRelease(key permitKey, st *permitState) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			var last bool
			permitMu.Lock()
			st.count--
			if st.count <= 0 {
				if activePermit[key] == st {
					delete(activePermit, key)
				}
				last = true
			}
			permitMu.Unlock()
			if !last {
				return
			}
			if e := st.f.release(st.path, st.rule); e != nil {
				log.Print("firewall cleanup: ", e)
			}
		})
	}
}
