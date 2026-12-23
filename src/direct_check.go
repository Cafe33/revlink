package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

func dialSetup(ctx context.Context, d *linkDialer, addr string) (net.Conn, error) {
	c, e := d.DialContext(ctx, "tcp", addr)
	if e == nil || ctx.Err() != nil || cloudMode(d.mode) {
		return c, e
	}
	var ne net.Error
	if !(errors.Is(e, syscall.ECONNREFUSED) || errors.Is(e, syscall.ECONNRESET) || errors.As(e, &ne) && ne.Timeout()) {
		return nil, e
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(180 * time.Millisecond):
	}
	return d.DialContext(ctx, "tcp", addr)
}

type directPath struct{ mode, peer, name, keys string }

func (p directPath) check(ctx context.Context, ports []int) ([]string, error) {
	if _, e := portList(ports); e != nil {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	key, e := loadToken(filepath.Join(p.keys, "token"))
	if e != nil {
		return nil, e
	}
	d, e := newLinkDialer(ctx, p.mode, p.peer, clientTLS(readText(filepath.Join(p.keys, "pin.txt")), p.name), key)
	if e != nil {
		return nil, e
	}
	out := make([]string, len(ports))
	var wg sync.WaitGroup
	for k := range min(4, len(ports)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := k; i < len(ports); i += 4 {
				if ctx.Err() != nil {
					out[i] = "not tested (time budget)"
					continue
				}
				out[i] = checkPort(ctx, d, p.peer, key, ports[i])
			}
		}()
	}
	wg.Wait()
	return out, nil
}
func checkPort(ctx context.Context, d *linkDialer, peer string, key []byte, port int) string {
	ctx, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	c, e := dialSetup(ctx, d, peer)
	if e != nil {
		return "link: " + cleanPanel(e.Error())
	}
	defer c.Close()
	defer closeOnCancel(ctx, c)()
	end, _ := ctx.Deadline()
	status, e := openUntil(c, port, linkProof(c, d.mode, key), end)
	if e != nil {
		return "open: " + cleanPanel(e.Error())
	}
	if status == targetOK {
		return "OK"
	}
	if status == targetFailed {
		return "target unavailable or not allowed"
	}
	return "invalid response"
}
func directPaths(r record, root string) ([]directPath, error) {
	if r.Wire != "balance" {
		if r.Reverse || r.Wire == "" {
			return nil, errors.New("direct entry required")
		}
		return []directPath{{r.Wire, r.Endpoint, r.Hostname, filepath.Join(root, "keys")}}, nil
	}
	b, e := os.ReadFile(filepath.Join(root, "routes.json"))
	if e != nil {
		return nil, e
	}
	var cfg groupConfig
	if e = json.Unmarshal(b, &cfg); e != nil {
		return nil, e
	}
	var paths []directPath
	for i, x := range cfg.Entries {
		if len(x.Args) == 0 || x.Args[0] != "direct-client" {
			continue
		}
		a := directPath{mode: x.Mode, keys: filepath.Join(root, fmt.Sprintf("k%d", i))}
		for j, v := range x.Args[:len(x.Args)-1] {
			switch v {
			case "--connect":
				a.peer = x.Args[j+1]
			case "--sni":
				a.name = x.Args[j+1]
			}
		}
		paths = append(paths, a)
	}
	if len(paths) == 0 {
		return nil, errors.New("no direct members")
	}
	return paths, nil
}
func auditDirect(r record) error {
	ports, e := replacementPorts(r)
	if e != nil {
		return e
	}
	paths, e := directPaths(r, filepath.Join(stateRoot, r.Name))
	if e != nil {
		return e
	}
	header("Direct access")
	fmt.Println("  Test configured TCP destinations only / no application data")
	for _, p := range paths {
		fmt.Println(aqua("  "+label(p.mode)) + "   " + cleanPanel(p.peer))
		result, err := p.check(context.Background(), ports)
		if err != nil {
			fmt.Println(gold("  " + cleanPanel(err.Error())))
			continue
		}
		for j, line := range result {
			s := gold(clipPanel(strings.TrimSpace(line), 56))
			if line == "OK" {
				s = lime(line)
			}
			fmt.Printf("  TCP %-5d  %s\n", ports[j], s)
		}
	}
	return nil
}
