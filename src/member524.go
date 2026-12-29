package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

var memberWrite sync.Mutex

func dynamicName(mode string) bool {
	switch mode {
	case "tcp", "https", "h2c", "http", "ws", "wss", "grpc", "bound", "gre", "ipip", "game", "udp", "udp-hop":
		return true
	}
	return false
}
func requestMemberName(dir, mode, name string) error {
	c, e := net.DialTimeout("unix", filepath.Join(dir, "name.sock"), time.Second)
	if e != nil {
		return fmt.Errorf("member control unavailable, check running Iran version: %w", e)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	if e = json.NewEncoder(c).Encode([2]string{mode, name}); e != nil {
		return e
	}
	var reply string
	if e = json.NewDecoder(c).Decode(&reply); e != nil {
		return e
	}
	if reply != "ok" {
		return errors.New(reply)
	}
	fmt.Println("  Updated this member for new connections.")
	return nil
}
func saveMemberName(dir, mode, name string) error {
	memberWrite.Lock()
	defer memberWrite.Unlock()
	f := filepath.Join(filepath.Dir(dir), "routes.json")
	raw, e := os.ReadFile(f)
	if e != nil {
		return e
	}
	var cfg groupConfig
	if e = json.Unmarshal(raw, &cfg); e != nil {
		return e
	}
	for i, x := range cfg.Entries {
		if fmt.Sprintf("k%d", i) != filepath.Base(dir) || x.Mode != mode || len(x.Args) < 2 || x.Args[0] != "direct-client" {
			continue
		}
		for j, a := range x.Args[:len(x.Args)-1] {
			if a == "--sni" {
				x.Args[j+1] = name
				return persist(f, cfg)
			}
		}
	}
	return errors.New("member changed, refresh")
}
func serveMemberName(ctx context.Context, dir, mode string, prepare func(string) (func(), error)) {
	l, e := localControl(filepath.Join(dir, "name.sock"))
	if e != nil {
		log.Print("member control: ", e)
		return
	}
	defer l.Close()
	stop := context.AfterFunc(ctx, func() { l.Close() })
	defer stop()
	for {
		c, e := l.Accept()
		if e != nil {
			return
		}
		c.SetDeadline(time.Now().Add(3 * time.Second))
		var req [2]string
		if json.NewDecoder(c).Decode(&req) == nil && req[0] == mode {
			n, err := normalizeSNI(req[1])
			if err == nil {
				var apply func()
				apply, err = prepare(n)
				if err == nil {
					err = saveMemberName(dir, mode, n)
				}
				if err == nil {
					apply()
				}
			}
			reply := "ok"
			if err != nil {
				reply = err.Error()
			}
			json.NewEncoder(c).Encode(reply)
		}
		c.Close()
	}
}
