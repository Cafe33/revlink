package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

type livePortsKey struct{}
type livePorts struct {
	fw  map[int]func()
	set atomic.Pointer[map[uint16]bool]
}

func portAllowed(ctx context.Context, fallback map[uint16]bool, port uint16) bool {
	if v, ok := ctx.Value(livePortsKey{}).(*livePorts); ok {
		if m := v.set.Load(); m != nil {
			return (*m)[port]
		}
	}
	return fallback[port]
}
func readPortsFile(root, name string) ([]int, error) {
	b, e := os.ReadFile(filepath.Join(root, name))
	if e != nil {
		return nil, e
	}
	var v []int
	if e = json.Unmarshal(b, &v); e != nil {
		return nil, e
	}
	_, e = portList(v)
	return v, e
}
func currentPorts(root string) ([]int, error) { return readPortsFile(root, "public-ports.json") }
func withCurrentPorts(r record) record {
	if r.Entry {
		if v, e := currentPorts(filepath.Join(stateRoot, r.Name)); e == nil {
			r.Kind = "Iran " + formatPorts(v)
		}
	}
	return r
}
func changeBackend(ctx context.Context, p pair, root string, c *selection, req selection) error {
	live, ok := ctx.Value(livePortsKey{}).(*livePorts)
	if !ok || !p.Split || !validRenew(p.renew) || !authorizedRenew(req, p.renew, c.Ports) || !slices.Equal(req.Ports, c.Ports) {
		return errors.New("stale or unauthorized port edit")
	}
	next, e := parsePorts(req.Session)
	if e != nil {
		return e
	}
	allowed, e := portList(next)
	if e != nil {
		return e
	}
	grants, _ := readPortsFile(root, "approved-ports.json")
	data := p
	if c.DataBase > 0 {
		data.Base = c.DataBase
	}
	committed := false
	defer func() {
		if !committed {
			live.trim(c.Ports)
		}
	}()
	for _, port := range next {
		if p.reserved(port) || data.reserved(port) {
			return fmt.Errorf("reserved port %d", port)
		}
		if slices.Contains(c.Ports, port) {
			continue
		}
		if customerTarget(port) {
			if err := live.open(ctx, p, port); err != nil {
				return err
			}
		} else if !slices.Contains(grants, port) {
			return fmt.Errorf("approve TCP %d on Kharej first: open this tunnel > p", port)
		}
	}
	updated := *c
	updated.Ports = next
	if e = persist(filepath.Join(root, "selected.json"), updated); e != nil {
		return e
	}
	live.set.Store(&allowed)
	committed = true
	live.trim(next)
	c.Ports = next
	return nil
}

type portEdit struct{ Old, Next []int }
type portSet struct {
	root      string
	ctx       context.Context
	ports     []int
	listeners map[int]net.Listener
	releases  map[int]func()
	start     func(net.Listener, int)
	syncPeer  func([]int, []int) error
}

func (ps *portSet) drop(n int) {
	ps.listeners[n].Close()
	delete(ps.listeners, n)
	if off := ps.releases[n]; off != nil {
		off()
		delete(ps.releases, n)
	}
}
func (ps *portSet) apply(edit portEdit) error {
	if _, e := portList(edit.Next); e != nil {
		return e
	}
	if !slices.Equal(edit.Old, ps.ports) {
		return errors.New("ports changed, reopen tunnel")
	}
	if slices.Equal(edit.Next, ps.ports) {
		return errors.New("unchanged")
	}
	pending := map[int]net.Listener{}
	defer func() {
		for _, l := range pending {
			l.Close()
		}
	}()
	for _, n := range edit.Next {
		if _, ok := ps.listeners[n]; ok {
			continue
		}
		l, e := net.Listen("tcp4", "0.0.0.0:"+strconv.Itoa(n))
		if e != nil {
			return e
		}
		pending[n] = trackPort(l)
	}
	tmp := filepath.Join(ps.root, "pending-ports.json")
	if e := persist(tmp, edit.Next); e != nil {
		return e
	}
	defer os.Remove(tmp)
	if e := ps.syncPeer(ps.ports, edit.Next); e != nil {
		return e
	}
	if e := os.Rename(tmp, filepath.Join(ps.root, "public-ports.json")); e != nil {
		return errors.Join(e, ps.syncPeer(edit.Next, ps.ports))
	}
	var warning error
	for n := range ps.listeners {
		if !slices.Contains(edit.Next, n) {
			if l, ok := ps.listeners[n].(*managedListener); ok {
				l.retire()
			}
			ps.drop(n)
			check, err := net.Listen("tcp4", "0.0.0.0:"+strconv.Itoa(n))
			if err != nil {
				warning = errors.Join(warning, fmt.Errorf("saved, but TCP %d failed rebind check: %w", n, err))
			} else {
				check.Close()
			}
		}
	}
	for n, l := range pending {
		ps.listeners[n] = l
		delete(pending, n)
		ps.releases[n] = permitCustomers(ps.ctx, ps.root, []net.Listener{l})
		ps.start(l, n)
	}
	ps.ports = edit.Next
	return warning
}
func syncPortEdit(root string, old, next []int) error {
	p, e := storedRoute(root)
	if e != nil {
		return e
	}
	var answer response
	req := selection{Mode: "port-edit", Ports: old, Session: formatPorts(next)}
	e = p.rpc(req, &answer)
	if e != nil && answer.Error == "" {
		e = p.rpc(req, &answer)
	}
	if e != nil {
		if answer.Error != "" {
			return fmt.Errorf("port sync: %w", e)
		}
		return fmt.Errorf("port sync: %w (both hosts need 4.5.15+)", e)
	}
	if answer.Note != formatPorts(next) {
		return errors.New("missing port confirmation")
	}
	return nil
}
func editSocket(root string) string { return filepath.Join(root, "ports.sock") }
func watchPorts(ctx context.Context, root string, ls []net.Listener, start func(net.Listener, int)) func() {
	fallback := func() func() { return permitCustomers(ctx, root, ls) }
	if !managedIran(root) {
		return fallback()
	}
	ports, e := currentPorts(root)
	if e != nil || len(ports) != len(ls) {
		return fallback()
	}
	if _, e = storedRoute(root); e != nil {
		return fallback()
	}
	ps := portSet{root, ctx, ports, map[int]net.Listener{}, map[int]func(){}, start, func(a, b []int) error { return syncPortEdit(root, a, b) }}
	for i, n := range ports {
		a, ok := ls[i].Addr().(*net.TCPAddr)
		if !ok || a.Port != n {
			return fallback()
		}
		ps.listeners[n] = ls[i]
	}
	ln, e := localControl(editSocket(root))
	if e != nil {
		fmt.Println("Port editing unavailable:", e)
		return fallback()
	}
	for n, l := range ps.listeners {
		ps.releases[n] = permitCustomers(ctx, root, []net.Listener{l})
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, e := ln.Accept()
			if e != nil {
				return
			}
			c.SetDeadline(time.Now().Add(90 * time.Second))
			var edit portEdit
			c.SetReadDeadline(time.Now().Add(3 * time.Second))
			e = json.NewDecoder(io.LimitReader(c, 2048)).Decode(&edit)
			if e == nil {
				e = ps.apply(edit)
			}
			var reply response
			if e != nil {
				reply.Error = e.Error()
			} else {
				reply.Note = formatPorts(ps.ports)
			}
			json.NewEncoder(c).Encode(reply)
			c.Close()
		}
	}()
	return func() {
		ln.Close()
		<-done
		for n := range ps.listeners {
			ps.drop(n)
		}
	}
}

func (m *menuReader) editPorts(r record) error {
	root := filepath.Join(stateRoot, r.Name)
	if !r.Entry {
		if r.Transport == "pending" {
			return errors.New("pair this tunnel first")
		}
		granted, _ := readPortsFile(root, "approved-ports.json")
		fmt.Println("  Additional approved targets:", formatPorts(granted))
		raw, e := m.read("  Replace approval list (6001,6002 / - clear / Enter cancel): ")
		if e != nil || raw == "" {
			return e
		}
		file := filepath.Join(root, "approved-ports.json")
		if raw == "-" {
			if e = os.Remove(file); os.IsNotExist(e) {
				return nil
			}
			return e
		}
		list, e := parsePorts(raw)
		if e != nil || len(list) == 0 {
			return errors.New("invalid list")
		}
		yes, e := m.read("  Allow Iran to expose these services publicly? Type allow: ")
		if e != nil || yes != "allow" {
			return e
		}
		return persist(file, list)
	}
	old, e := currentPorts(root)
	if e != nil {
		return errors.New("no managed port list, re-pair this legacy tunnel")
	}
	fmt.Println("  Public TCP:", formatPorts(old))
	op, e := m.choice("Manage ports", "Add", "Remove", "Replace", "Back")
	if e != nil || op == 4 {
		return e
	}
	i := -1
	if op != 1 {
		labels := strings.Split(formatPorts(old), ",")
		pick, e := m.choice("Select current port", append(labels, "Back")...)
		if e != nil || pick > len(old) {
			return e
		}
		i = pick - 1
	}
	next := slices.Clone(old)
	if op == 2 {
		if len(old) == 1 {
			return errors.New("last port: use Stop or Delete instead")
		}
		next = slices.Delete(next, i, i+1)
	} else {
		raw, e := m.read("  New TCP port: ")
		if e != nil || raw == "" {
			return e
		}
		n, e := strconv.Atoi(raw)
		if e != nil || !validPort(n) {
			return errors.New("invalid TCP port")
		}
		if op == 1 {
			next = append(next, n)
		} else {
			next[i] = n
		}
	}
	if _, e = portList(next); e != nil {
		return e
	}
	fmt.Printf("  Public TCP %s -> %s\n", formatPorts(old), formatPorts(next))
	if i >= 0 {
		fmt.Printf("  Active sessions on TCP %d will close.\n", old[i])
	}
	a, e := m.read("  [1] Apply   Enter cancel > ")
	if e != nil || a != "1" {
		return e
	}
	c, e := net.DialTimeout("unix", editSocket(root), time.Second)
	if e != nil {
		return fmt.Errorf("start the updated Iran tunnel first: %w", e)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(95 * time.Second))
	if e = json.NewEncoder(c).Encode(portEdit{old, next}); e != nil {
		return e
	}
	var reply response
	if e = json.NewDecoder(c).Decode(&reply); e != nil {
		return e
	}
	if reply.Error != "" {
		return errors.New(cleanPanel(reply.Error))
	}
	fmt.Println("  Active TCP:", reply.Note)
	return nil
}
