package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"time"
)

type trialKey struct{}

func trial(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return errors.New("trial kharej | cloud | iran")
	}
	dir, e := os.MkdirTemp("", "revlink-trial-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(dir)
	keys := filepath.Join(dir, "keys")
	m := menuReader{input: bufio.NewScanner(os.Stdin)}
	ctx, cancel := context.WithTimeout(context.WithValue(ctx, trialKey{}, true), 10*time.Minute)
	defer cancel()
	switch args[0] {
	case "cloud", "kharej":
		ip := ""
		base := 443
		if args[0] == "kharej" {
			ip, e = m.read("Kharej public IPv4: ")
			if e != nil || !goodIP(ip) {
				return errors.New("invalid IPv4")
			}
			base, e = freshBase()
			if e != nil {
				return e
			}
			fmt.Printf("Allow on Iran from Kharej: TCP %d UDP %d-%d ICMP echo\n", base+1, base+1, base+3)
		}
		if e = initKeys([]string{"--dir", keys}); e != nil {
			return e
		}
		p := pair{ip, "", readText(filepath.Join(keys, "pin.txt")), readText(filepath.Join(keys, "token")), base, time.Now().Add(10 * time.Minute).Unix(), "", false, false, false, 0, "", "", "", false, 0, "", 0, false, "", nil}
		fmt.Println("Temporary benchmark only. Private code expires in 10 minutes. Ctrl+C to stop.")
		showCode(p)
		if p.cloud() {
			return serveOrigin(ctx, p, dir, "127.0.0.1")
		}
		return servePair(ctx, p, dir, "127.0.0.1")
	case "iran":
		raw, e := m.read("Private RV42 code: ")
		if e != nil {
			return e
		}
		p, e := decodePair(raw)
		if e != nil {
			return e
		}
		name := ""
		probes := []probe{{"tcp", false}, {"udp", false}, {"udp-hop", false}, {"icmp", false}, {"tcp", true}, {"udp", true}, {"udp-hop", true}, {"icmp", true}}
		if p.cloud() {
			raw, e = m.read("Cloudflare hostname: ")
			if e != nil {
				return e
			}
			name, e = domain(raw)
			if e != nil || p.IP != "" && name != p.IP {
				return errors.New("invalid hostname")
			}
			p.IP = name
			probes = plan(true, name)
		} else if e = initKeys([]string{"--dir", keys}); e != nil {
			return e
		}
		if e = p.call(selection{Mode: "pause"}); e != nil {
			return e
		}
		old := log.Writer()
		log.SetOutput(io.Discard)
		defer log.SetOutput(old)
		key, _ := base64.RawURLEncoding.DecodeString(p.Token)
		fmt.Println("Receiver Mbps / 2s or 128 MiB per direction / no customer ports")
		passed := 0
		for _, v := range probes {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			fmt.Printf("%-8s %-10s ", direction(v.rev), label(v.m))
			var r sample
			if v.rev {
				r, e = p.reverseTest(ctx, v.m, name, dir, 20)
			} else {
				e = p.call(selection{Mode: v.m, SNI: name})
				if e == nil {
					r, e = measure(ctx, v.m, p.addr(v.m), name, p.Pin, key, 20)
				}
			}
			if e != nil {
				fmt.Printf("FAIL %q\n", e.Error())
			} else {
				passed++
				fmt.Printf("RTT %.1f ms | DOWN %.1f | UP %.1f\n", r.RTT, r.Down, r.Up)
			}
			if err := p.call(selection{Mode: "pause"}); err != nil {
				return err
			}
		}
		fmt.Printf("Passed %d/%d\n", passed, len(probes))
		if passed == 0 {
			return errors.New("no successful route")
		}
		return nil
	default:
		return errors.New("trial kharej | cloud | iran")
	}
}
