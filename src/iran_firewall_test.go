package main

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type mockIranListen struct {
	net.Listener
	a *net.TCPAddr
}

func (l mockIranListen) Addr() net.Addr { return l.a }
func TestIranScopedRules(t *testing.T) {
	root := filepath.Join(t.TempDir(), "revlink-v42-bridge-0123456789ab")
	if e := os.Mkdir(root, 0700); e != nil {
		t.Fatal(e)
	}
	var add, del []string
	f := firewall{root, "iptables", func(bin string, args ...string) (string, error) {
		v := strings.Join(args, " ")
		if strings.Contains(v, "-C INPUT") {
			if len(add) > len(del) {
				return "", nil
			}
			return "Bad rule", errors.New("absent")
		}
		if strings.Contains(v, "-I INPUT") {
			add = append(add, v)
		} else if strings.Contains(v, "-D INPUT") {
			del = append(del, v)
		}
		return "", nil
	}}
	ctx := context.WithValue(context.Background(), fwKey{}, f)
	permitLink(ctx, "192.0.2.1", 32120, "udp-hop", "", true)()
	if len(add) != 1 || !strings.Contains(add[0], "-s 192.0.2.1/32 -p udp --dport 32120:32122") || len(del) != 1 {
		t.Fatal(add, del)
	}
	ls := []net.Listener{mockIranListen{nil, &net.TCPAddr{IP: net.IPv4zero, Port: 6003}}, mockIranListen{nil, &net.TCPAddr{IP: net.IPv4zero, Port: 22}}, mockIranListen{nil, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 6001}}}
	permitCustomers(ctx, root, ls)()
	if len(add) != 1 {
		t.Fatal("old installation changed")
	}
	if e := markPublicPorts(root, []int{6003, 6001}); e != nil {
		t.Fatal(e)
	}
	permitCustomers(ctx, root, ls)()
	if len(add) != 2 || len(del) != 2 || !strings.Contains(add[1], "-s 0.0.0.0/0 -p tcp --dport 6003") {
		t.Fatal(add, del)
	}
}
