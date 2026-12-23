package main

import (
	"context"
	"encoding/json"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
)

func managedIran(root string) bool {
	return filepath.Dir(root) == stateRoot && unitID.MatchString(filepath.Base(root)) && strings.HasPrefix(filepath.Base(root), "revlink-v42-bridge-")
}
func iranFirewall(ctx context.Context, root string) context.Context {
	if !managedIran(root) || ctx.Value(fwKey{}) != nil {
		return ctx
	}
	return withFirewall(ctx, root)
}
func trialFirewall(ctx context.Context) (context.Context, func()) {
	noop := func() {}
	r, e := newRecord("bridge", "")
	if e != nil {
		log.Print(e)
		return ctx, noop
	}
	tmp, e := os.MkdirTemp("", "rv-fw-")
	if e != nil {
		log.Print(e)
		return ctx, noop
	}
	root := filepath.Join(tmp, r.Name)
	if e = os.Mkdir(root, 0700); e != nil {
		os.Remove(tmp)
		log.Print(e)
		return ctx, noop
	}
	return withFirewall(ctx, root), func() {
		if err := cleanRules(root); err != nil {
			log.Print(err)
			return
		}
		os.Remove(root)
		os.Remove(tmp)
	}
}
func markPublicPorts(root string, ports []int) error {
	if _, e := portList(ports); e != nil {
		return e
	}
	return persist(filepath.Join(root, "public-ports.json"), ports)
}
func permitCustomers(ctx context.Context, root string, ls []net.Listener) func() {
	noop := func() {}
	f, ok := ctx.Value(fwKey{}).(firewall)
	if !ok || f.root != root || f.backend == "" {
		return noop
	}
	var list []int
	b, e := os.ReadFile(filepath.Join(root, "public-ports.json"))
	if e != nil || json.Unmarshal(b, &list) != nil {
		return noop
	}
	ports, e := portList(list)
	if e != nil {
		return noop
	}
	var undo []func()
	for _, l := range ls {
		a, ok := l.Addr().(*net.TCPAddr)
		if !ok || !a.IP.Equal(net.IPv4zero) || !validPort(a.Port) || !ports[uint16(a.Port)] {
			continue
		}
		undo = append(undo, permitLink(ctx, "0.0.0.0/0", a.Port, "customer", "", false))
	}
	return func() {
		for _, off := range undo {
			off()
		}
	}
}
