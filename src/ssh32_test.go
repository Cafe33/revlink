package main

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"golang.org/x/crypto/ssh"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

func TestSSH32Inputs(t *testing.T) {
	for _, s := range []string{"-1", "0", "65536", "1/2", "80\n"} {
		if sshPort(s) {
			t.Fatal(s)
		}
	}
	if !sshPort("6001") {
		t.Fatal()
	}
	if _, e := newFarm("root@abc%u"); e == nil {
		t.Fatal()
	}
}

func TestSSH32Local(t *testing.T) {
	_, key, _ := ed25519.GenerateKey(nil)
	sign, _ := ssh.NewSignerFromKey(key)
	cfg := &ssh.ServerConfig{NoClientAuth: true}
	cfg.AddHostKey(sign)
	listen := func() net.Listener {
		l, e := net.Listen("tcp4", "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		return l
	}
	s := listen()
	defer s.Close()
	go func() {
		for {
			a, e := s.Accept()
			if e != nil {
				return
			}
			go func() {
				c, ch, r, e := ssh.NewServerConn(a, cfg)
				if e != nil {
					a.Close()
					return
				}
				defer c.Close()
				go ssh.DiscardRequests(r)
				for x := range ch {
					if x.ChannelType() != "direct-tcpip" {
						x.Reject(ssh.UnknownChannelType, "")
						continue
					}
					b, r, e := x.Accept()
					if e != nil {
						return
					}
					go ssh.DiscardRequests(r)
					go func() { defer b.Close(); io.Copy(b, b) }()
				}
			}()
		}
	}()
	f := &sshFarm{addr: s.Addr().String(), gate: make(chan struct{}, 4), cfg: &ssh.ClientConfig{User: "test", HostKeyCallback: ssh.FixedHostKey(sign.PublicKey())}}
	defer f.close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	l := listen()
	defer l.Close()
	go f.serve(ctx, l, "6001")
	var w sync.WaitGroup
	for i := 0; i < 32; i++ {
		w.Add(1)
		go func(n byte) {
			defer w.Done()
			c, e := net.Dial("tcp", l.Addr().String())
			if e != nil {
				t.Error(e)
				return
			}
			defer c.Close()
			c.SetDeadline(time.Now().Add(12 * time.Second))
			c.Write([]byte{n})
			b := make([]byte, 1)
			if _, e = io.ReadFull(c, b); e != nil || b[0] != n {
				t.Error(n, e)
			}
		}(byte(i))
	}
	w.Wait()
}

func TestSSH32Rank(t *testing.T) {
	_, key, _ := ed25519.GenerateKey(nil)
	sign, _ := ssh.NewSignerFromKey(key)
	cfg := &ssh.ServerConfig{NoClientAuth: true}
	cfg.AddHostKey(sign)
	listen := func() net.Listener {
		l, e := net.Listen("tcp4", "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		return l
	}
	s := listen()
	defer s.Close()
	go func() {
		for {
			a, e := s.Accept()
			if e != nil {
				return
			}
			go func() {
				c, ch, r, e := ssh.NewServerConn(a, cfg)
				if e != nil {
					a.Close()
					return
				}
				defer c.Close()
				go ssh.DiscardRequests(r)
				for x := range ch {
					if x.ChannelType() == "session" {
						b, req, _ := x.Accept()
						go func() { defer b.Close(); q := <-req; q.Reply(true, nil); sshTarget32(b) }()
						continue
					}
					if x.ChannelType() != "direct-tcpip" {
						x.Reject(ssh.UnknownChannelType, "")
						continue
					}
					b, r, e := x.Accept()
					if e != nil {
						return
					}
					go ssh.DiscardRequests(r)
					payload := x.ExtraData()
					go func() {
						defer b.Close()
						var dest struct {
							Host    string
							Port    uint32
							Src     string
							SrcPort uint32
						}
						ssh.Unmarshal(payload, &dest)
						d, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", dest.Port))
						if err != nil {
							return
						}
						defer d.Close()
						go io.Copy(d, b)
						io.Copy(b, d)
					}()
				}
			}()
		}
	}()
	f := &sshFarm{addr: s.Addr().String(), gate: make(chan struct{}, 4), cfg: &ssh.ClientConfig{User: "test", HostKeyCallback: ssh.FixedHostKey(sign.PublicKey())}}
	defer f.close()
	r, e := sshRank(f)
	if e != nil || r.score() <= 0 || f.next.Load() != 34 {
		t.Fatal(r.Down, r.Up, e, f.next.Load())
	}
	t.Log(r.Down, r.Up)
}
