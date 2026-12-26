package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// kharejCode shows the pairing code of a Kharej tunnel again. A pending code is
// renewed when it expired. A paired tunnel needs a pairing reset first, because
// the running agent accepts only the paired Iran entry.
func (m *menuReader) kharejCode(r record) error {
	if r.Entry || !unitID.MatchString(r.Name) {
		return errors.New("run this on a Kharej tunnel")
	}
	root := filepath.Join(stateRoot, r.Name)
	var p pair
	if e := json.Unmarshal([]byte(readText(filepath.Join(root, "pair.json"))), &p); e != nil {
		return errors.New("no saved pairing code for this tunnel")
	}
	selected := filepath.Join(root, "selected.json")
	reset := false
	if _, e := os.Stat(selected); e == nil {
		fmt.Println(gold("  This tunnel is already paired with an Iran server."))
		fmt.Println("  A new Iran entry can pair only after a reset. The current link stops")
		fmt.Println("  until Iran pastes the code. Approved ports stay as they are.")
		a, e := m.read("  Type reset to reset pairing, or Enter to cancel: ")
		if e != nil || a != "reset" {
			return e
		}
		if e = os.Rename(selected, selected+".old"); e != nil {
			return e
		}
		reset = true
	}
	if !reset && p.Until > time.Now().Add(time.Minute).Unix() {
		showCode(p)
		return nil
	}
	p.Until = time.Now().Add(30 * time.Minute).Unix()
	if e := persist(filepath.Join(root, "pair.json"), p); e != nil {
		return e
	}
	if e := system("restart", r.Name+".service"); e != nil {
		return e
	}
	showCode(p)
	return nil
}

// swapIP replaces whole IPv4 tokens only, so 1.2.3.4 never matches 11.2.3.45.
func swapIP(raw, old, next string) (string, int) {
	re := regexp.MustCompile(`(^|[^0-9.])` + regexp.QuoteMeta(old) + `($|[^0-9.])`)
	n := 0
	out := re.ReplaceAllStringFunc(raw, func(s string) string {
		n++
		return strings.Replace(s, old, next, 1)
	})
	return out, n
}

// changeKharejIP points an Iran tunnel at a new address of the same Kharej
// server: unit arguments, saved routes and the saved retest code.
func (m *menuReader) changeKharejIP(r record) error {
	if !r.Entry || !unitID.MatchString(r.Name) {
		return errors.New("run this on an Iran tunnel")
	}
	root := filepath.Join(stateRoot, r.Name)
	old := ""
	var saved savedRoute
	var sp pair
	hasSaved := false
	if b, e := os.ReadFile(filepath.Join(root, "retest.json")); e == nil && json.Unmarshal(b, &saved) == nil {
		if p, e := parseCode(saved.Code, true); e == nil && !p.cloud() {
			sp, old, hasSaved = p, p.IP, true
		}
	}
	if old == "" {
		if host, _, e := net.SplitHostPort(r.Endpoint); e == nil && goodIP(host) {
			old = host
		}
	}
	if !goodIP(old) {
		return errors.New("no Kharej IPv4 found (Cloudflare or legacy tunnel). Pair again with a new code")
	}
	fmt.Println("  Current Kharej IP   " + aqua(old))
	fmt.Println(muted("  Use this when the same Kharej server got a new IP. A different server needs a new code."))
	raw, e := m.read("  New Kharej IPv4 (Enter to cancel): ")
	if e != nil || raw == "" {
		return e
	}
	next := strings.TrimSpace(raw)
	if !goodIP(next) || next == old {
		return errors.New("enter a different public IPv4")
	}
	if hasSaved && next == sp.Iran {
		return errors.New("Kharej and Iran must differ")
	}
	type change struct {
		path, body string
		mode       os.FileMode
	}
	var todo []change
	total := 0
	for _, f := range []string{filepath.Join(unitRoot, r.Name+".service"), filepath.Join(root, "meta.json"), filepath.Join(root, "entry.json"), filepath.Join(root, "routes.json")} {
		b, e := os.ReadFile(f)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return e
		}
		out, n := swapIP(string(b), old, next)
		if n == 0 {
			continue
		}
		info, e := os.Stat(f)
		if e != nil {
			return e
		}
		todo = append(todo, change{f, out, info.Mode().Perm()})
		total += n
	}
	if hasSaved {
		sp.IP = next
		saved.Code = sp.encode()
		total++
	}
	if total == 0 {
		return errors.New("no Kharej address found in this tunnel's files")
	}
	fmt.Printf("  Kharej IP  %s  ->  %s   (%d places)\n", old, aqua(next), total)
	a, e := m.read("  [1] Apply and restart   Enter cancel > ")
	if e != nil || a != "1" {
		return e
	}
	for _, c := range todo {
		if e = os.WriteFile(c.path+".tmp", []byte(c.body), c.mode); e != nil {
			return e
		}
		if e = os.Rename(c.path+".tmp", c.path); e != nil {
			return e
		}
	}
	if hasSaved {
		if e = persist(filepath.Join(root, "retest.json"), saved); e != nil {
			return e
		}
	}
	if e = system("daemon-reload"); e != nil {
		return e
	}
	if e = system("restart", r.Name+".service"); e != nil {
		return e
	}
	fmt.Println("  " + lime("Updated") + "  Kharej " + next + "  /  firewall rules follow the new address")
	return nil
}
