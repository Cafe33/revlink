package main

import (
	"context"
	"fmt"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
	"log"
	"net"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type sshLane struct {
	sync.Mutex
	c *ssh.Client
}
type sshFarm struct {
	lanes [32]sshLane
	next  atomic.Uint32
	addr  string
	cfg   *ssh.ClientConfig
	gate  chan struct{}
}

func newFarm(peer string) (*sshFarm, error) {
	if !regexp.MustCompile("^[a-zA-Z_][a-zA-Z0-9_-]*@[a-zA-Z0-9][a-zA-Z0-9.-]*$").MatchString(peer) {
		return nil, fmt.Errorf("expected user@host")
	}
	v := strings.Split(peer, "@")
	check, e := knownhosts.New("/root/.ssh/known_hosts")
	if e != nil {
		return nil, e
	}
	var keys []ssh.Signer
	for _, n := range []string{"id_ed25519", "id_rsa"} {
		b, e := os.ReadFile("/root/.ssh/" + n)
		if e == nil {
			k, e := ssh.ParsePrivateKey(b)
			if e == nil {
				keys = append(keys, k)
			}
		}
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("need an unlocked SSH key in /root/.ssh")
	}
	return &sshFarm{addr: v[1] + ":22", gate: make(chan struct{}, 4), cfg: &ssh.ClientConfig{User: v[0], HostKeyCallback: check, Auth: []ssh.AuthMethod{ssh.PublicKeys(keys...)}}}, nil
}
func (f *sshFarm) client(ctx context.Context) (*ssh.Client, error) {
	l := &f.lanes[(f.next.Add(1)-1)%32]
	l.Lock()
	if ctx.Err() != nil {
		l.Unlock()
		return nil, ctx.Err()
	}
	if l.c == nil {
		select {
		case f.gate <- struct{}{}:
		case <-ctx.Done():
			l.Unlock()
			return nil, ctx.Err()
		}
		defer func() { <-f.gate }()
		raw, e := (&net.Dialer{Timeout: 6 * time.Second}).DialContext(ctx, "tcp", f.addr)
		if e != nil {
			l.Unlock()
			return nil, e
		}
		raw.SetDeadline(time.Now().Add(8 * time.Second))
		ch, in, req, e := ssh.NewClientConn(raw, f.addr, f.cfg)
		if e != nil {
			raw.Close()
			l.Unlock()
			return nil, e
		}
		raw.SetDeadline(time.Time{})
		l.c = ssh.NewClient(ch, in, req)
		go func(c *ssh.Client) {
			c.Wait()
			l.Lock()
			if l.c == c {
				l.c = nil
			}
			l.Unlock()
		}(l.c)
	}
	c := l.c
	l.Unlock()
	return c, nil
}
func (f *sshFarm) open(ctx context.Context, port string) (net.Conn, error) {
	c, e := f.client(ctx)
	if e != nil {
		return nil, e
	}
	return c.DialContext(ctx, "tcp", "127.0.0.1:"+port)
}
func (f *sshFarm) serve(ctx context.Context, ln net.Listener, port string) error {
	defer context.AfterFunc(ctx, func() { ln.Close() })()
	limit := make(chan struct{}, 1024)
	for {
		a, e := ln.Accept()
		if e != nil {
			return e
		}
		select {
		case limit <- struct{}{}:
		default:
			a.Close()
			continue
		}
		go func() {
			defer func() { <-limit }()
			defer a.Close()
			op, cancel := context.WithTimeout(ctx, 20*time.Second)
			b, e := f.open(op, port)
			cancel()
			if e != nil {
				log.Print(e)
				return
			}
			defer b.Close()
			relay(ctx, a, b, 10*time.Minute, new(atomic.Uint64), new(atomic.Uint64))
		}()
	}
}
func sshPort(s string) bool {
	n, e := strconv.Atoi(s)
	return e == nil && n > 0 && n <= 65535 && strconv.Itoa(n) == s
}
func sshRun32(ctx context.Context, args []string) error {
	if len(args) != 2 || !sshPort(args[1]) {
		return fmt.Errorf("ssh32 user@host port")
	}
	f, e := newFarm(args[0])
	if e != nil {
		return e
	}
	ln, e := net.Listen("tcp4", "0.0.0.0:"+args[1])
	if e != nil {
		return e
	}
	defer ln.Close()
	return f.serve(ctx, ln, args[1])
}
func sshSystem(args ...string) error {
	c := exec.Command("systemctl", args...)
	c.Stdout = os.Stdout
	c.Stderr = os.Stderr
	return c.Run()
}
func (m *menuReader) sshPanel() error {
	j, e := m.choice("SSH Direct / Iran -> Kharej :22", "Create public TCP forward", "Speed test 32 streams (remote loopback iperf3 :25257)", "List SSH services", "Remove SSH forward", "Back")
	if e != nil || j == 5 {
		return e
	}
	if j == 3 {
		return sshSystem("list-units", "--all", "--no-pager", "revlink-ssh32-*.service")
	}
	port := "25257"
	if j != 2 {
		port, e = m.read("  Customer TCP port (same on both hosts) > ")
		if e != nil || !sshPort(port) {
			return fmt.Errorf("invalid port")
		}
	}
	unit := "revlink-ssh32-" + port + ".service"
	path := "/etc/systemd/system/" + unit
	if j == 4 {
		ok, _ := m.read("  Type delete to remove " + unit + " > ")
		if ok != "delete" {
			return nil
		}
		if e = sshSystem("disable", "--now", unit); e != nil {
			return e
		}
		if e = os.Remove(path); e != nil {
			return e
		}
		return sshSystem("daemon-reload")
	}
	peer, e := m.read("  SSH user@host > ")
	if e != nil {
		return e
	}
	return m.sshInstall(peer, port, j)
}
func (m *menuReader) sshInstall(peer, port string, j int) error {
	unit := "revlink-ssh32-" + port + ".service"
	path := "/etc/systemd/system/" + unit
	f, e := newFarm(peer)
	if e != nil {
		return e
	}
	defer f.close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	op, end := context.WithTimeout(ctx, 15*time.Second)
	defer end()
	b, e := f.open(op, port)
	if e != nil {
		return e
	}
	b.Close()
	if j == 2 {
		unlock, e := testLock()
		if e != nil {
			return e
		}
		defer unlock()
		ln, e := net.Listen("tcp4", "127.0.0.1:0")
		if e != nil {
			return e
		}
		defer ln.Close()
		go f.serve(ctx, ln, port)
		for _, rev := range []bool{true, false} {
			args := []string{"-c", "127.0.0.1", "-p", strconv.Itoa(ln.Addr().(*net.TCPAddr).Port), "-P", "32", "-t", "10", "-O", "3", "-f", "m"}
			if rev {
				fmt.Println("DOWNLOAD")
				args = append(args, "-R")
			} else {
				fmt.Println("UPLOAD")
			}
			t, stop := context.WithTimeout(ctx, 70*time.Second)
			cmd := exec.CommandContext(t, "iperf3", args...)
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			e = cmd.Run()
			stop()
			if e != nil {
				return e
			}
		}
		return nil
	}
	ok, _ := m.read("  Public 0.0.0.0:" + port + " -> " + peer + " loopback. Type apply > ")
	if ok != "apply" {
		return nil
	}
	ln, e := net.Listen("tcp4", "0.0.0.0:"+port)
	if e != nil {
		return e
	}
	ln.Close()
	file, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if e != nil {
		return e
	}
	_, e = file.WriteString("[Unit]\nDescription=RevLink SSH32 " + peer + "\nAfter=network-online.target\n[Service]\nExecStart=/opt/revlink-v42/revlink ssh32 " + peer + " " + port + "\nRestart=on-failure\nRestartSec=5\n[Install]\nWantedBy=multi-user.target\n")
	file.Close()
	if e == nil {
		e = sshSystem("daemon-reload")
	}
	if e == nil {
		e = sshSystem("enable", "--now", unit)
	}
	if e == nil {
		time.Sleep(time.Second)
		e = sshSystem("is-active", unit)
	}
	if e != nil {
		sshSystem("disable", "--now", unit)
		os.Remove(path)
		sshSystem("daemon-reload")
	}
	return e
}

func (f *sshFarm) close() {
	for i := range f.lanes {
		l := &f.lanes[i]
		l.Lock()
		c := l.c
		l.c = nil
		l.Unlock()
		if c != nil {
			c.Close()
		}
	}
}
