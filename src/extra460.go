package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

func multiEntry(ctx context.Context, roots []string) error {
	if len(roots) < 2 {
		return errors.New("multi-entry requires two or more absolute group directories")
	}
	ports := map[int]bool{}
	for _, root := range roots {
		var g groupConfig
		if !filepath.IsAbs(root) || json.Unmarshal([]byte(readText(filepath.Join(root, "routes.json"))), &g) != nil || len(g.Entries) == 0 {
			return fmt.Errorf("invalid group %s", root)
		}
		if managedIran(root) {
			if v, e := currentPorts(root); e == nil {
				g.Ports = v
			} else if !os.IsNotExist(e) {
				return e
			}
		}
		if len(g.Ports) == 0 {
			return errors.New("empty port list")
		}
		for _, p := range g.Ports {
			if p < 1 || p > 65535 || ports[p] {
				return fmt.Errorf("invalid or duplicate port %d", p)
			}
			ports[p] = true
		}
		for _, x := range g.Entries {
			if nativeLink(x.Mode) || len(x.Args) < 2 || (x.Args[0] != "portal" && x.Args[0] != "direct-client") {
				return fmt.Errorf("unsupported group member in %s", root)
			}
		}
	}
	results := make(chan error, len(roots))
	for _, r := range roots {
		go func() {
			e := groupEntry(ctx, r)
			if e != nil {
				log.Printf("group %s: %v", r, e)
			}
			results <- e
		}()
	}
	var err error
	for range roots {
		err = errors.Join(err, <-results)
	}
	return err
}

type splitHub struct {
	mu      sync.Mutex
	waiting map[[32]byte]chan net.Conn
	key     []byte
	target  string
}

func splitMAC(k, challenge, id []byte, leg byte) []byte {
	m := hmac.New(sha256.New, k)
	m.Write(challenge)
	m.Write(id)
	m.Write([]byte{leg})
	return m.Sum(nil)
}
func splitDial(ctx context.Context, addr string) (net.Conn, error) {
	d := net.Dialer{Timeout: 5 * time.Second}
	return d.DialContext(ctx, "tcp4", addr)
}
func splitPump(ctx context.Context, local, in, out net.Conn) {
	closeAll := sync.OnceFunc(func() { local.Close(); in.Close(); out.Close() })
	defer closeAll()
	defer context.AfterFunc(ctx, closeAll)()
	done := make(chan bool, 2)
	pump := func(d, s net.Conn) {
		_, e := io.Copy(d, s)
		if e == nil {
			e = d.(interface{ CloseWrite() error }).CloseWrite()
		}
		done <- e == nil
	}
	go pump(local, in)
	go pump(out, local)
	if !<-done {
		closeAll()
	}
	select {
	case <-done:
	case <-time.After(2 * time.Minute):
		closeAll()
		<-done
	}
}
func (h *splitHub) exit(ctx context.Context, c net.Conn, leg byte) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	var challenge, id, signature [32]byte
	rand.Read(challenge[:])
	if _, e := c.Write(challenge[:]); e != nil {
		return
	}
	if _, e := io.ReadFull(c, id[:]); e != nil {
		return
	}
	if _, e := io.ReadFull(c, signature[:]); e != nil || !hmac.Equal(signature[:], splitMAC(h.key, challenge[:], id[:], leg)) {
		return
	}
	h.mu.Lock()
	if leg == 0 {
		if h.waiting[id] != nil {
			h.mu.Unlock()
			return
		}
		ch := make(chan net.Conn)
		h.waiting[id] = ch
		h.mu.Unlock()
		defer func() { h.mu.Lock(); delete(h.waiting, id); h.mu.Unlock() }()
		if _, e := c.Write([]byte{1}); e != nil {
			return
		}
		select {
		case down := <-ch:
			defer down.Close()
			target, e := splitDial(ctx, h.target)
			if e != nil {
				return
			}
			c.SetDeadline(time.Time{})
			down.SetDeadline(time.Time{})
			splitPump(ctx, target, c, down)
		case <-ctx.Done():
		case <-time.After(10 * time.Second):
		}
		return
	}
	ch := h.waiting[id]
	h.mu.Unlock()
	if ch == nil {
		return
	}
	// Keep ownership until the upload handler closes this leg.
	done := make(chan struct{})
	wrapped := &splitOwned{Conn: c, done: done}
	select {
	case ch <- wrapped:
		<-done
	case <-ctx.Done():
	case <-time.After(10 * time.Second):
	}
}

type splitOwned struct {
	net.Conn
	done chan struct{}
	once sync.Once
}

func (c *splitOwned) Close() error      { c.once.Do(func() { close(c.done) }); return c.Conn.Close() }
func (c *splitOwned) CloseWrite() error { return c.Conn.(*net.TCPConn).CloseWrite() }
func (h *splitHub) entry(ctx context.Context, c net.Conn, paths []string) {
	defer c.Close()
	var id [32]byte
	rand.Read(id[:])
	var legs [2]net.Conn
	for i, a := range paths {
		l, e := splitDial(ctx, a)
		if e != nil {
			return
		}
		defer l.Close()
		legs[i] = l
		l.SetDeadline(time.Now().Add(10 * time.Second))
		var challenge [32]byte
		if _, e = io.ReadFull(l, challenge[:]); e != nil {
			return
		}
		if _, e = l.Write(append(id[:], splitMAC(h.key, challenge[:], id[:], byte(i))...)); e != nil {
			return
		}
		if i == 0 {
			var ack [1]byte
			if _, e = io.ReadFull(l, ack[:]); e != nil || ack[0] != 1 {
				return
			}
		}
		l.SetDeadline(time.Time{})
	}
	splitPump(ctx, c, legs[1], legs[0])
}
func splitRun(parent context.Context, exit bool, args []string) error {
	if len(args) != 4 {
		return errors.New("expected UP_PORT DOWN_PORT LOCAL_PORT KEY_FILE")
	}
	var a []string
	for _, s := range args[:3] {
		p, e := strconv.Atoi(s)
		if e != nil || p < 1 || p > 65535 {
			return errors.New("invalid port")
		}
		a = append(a, fmt.Sprintf("127.0.0.1:%d", p))
	}
	if a[0] == a[1] || a[2] == a[0] || a[2] == a[1] {
		return errors.New("ports must differ")
	}
	b, e := os.ReadFile(args[3])
	if e != nil {
		return e
	}
	k, e := hex.DecodeString(strings.TrimSpace(string(b)))
	if e != nil || len(k) != 32 {
		return errors.New("expected 32-byte hex key")
	}
	h := splitHub{waiting: make(map[[32]byte]chan net.Conn), key: k, target: a[2]}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	bind := a[2:]
	if exit {
		bind = a[:2]
	}
	errs := make(chan error, 2)
	for i, addr := range bind {
		l, e := net.Listen("tcp4", addr)
		if e != nil {
			return e
		}
		defer l.Close()
		slots := make(chan struct{}, 256)
		go func() {
			for {
				c, e := l.Accept()
				if e != nil {
					errs <- e
					return
				}
				select {
				case slots <- struct{}{}:
					go func() {
						defer func() { <-slots }()
						defer context.AfterFunc(ctx, func() { c.Close() })()
						if exit {
							h.exit(ctx, c, byte(i))
						} else {
							h.entry(ctx, c, a[:2])
						}
					}()
				default:
					c.Close()
				}
			}
		}()
	}
	select {
	case <-ctx.Done():
		return nil
	case e := <-errs:
		return e
	}
}
