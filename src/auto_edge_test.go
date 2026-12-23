package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestAutoEdgeChoice(t *testing.T) {
	var ports []int
	run := func(n int) (sample, error) {
		ports = append(ports, n)
		if n == 443 {
			return sample{}, errors.New("port busy")
		}
		r := sample{Down: 300, Up: 300, RTT: 30}
		if n == 2087 {
			r.Down = 900
			r.Up = 600
		}
		if n == 2053 {
			r.Down = 2000
			r.Up = 1
		}
		return r, nil
	}
	best, e := bestCloud("cf-ws", nil, run)
	if e != nil || best.Edge != 2087 || !reflect.DeepEqual(ports, edgePorts) || !strings.Contains(row45(1, best), "2087") {
		t.Fatal(e, best, ports)
	}
	ports = nil
	_, e = bestCloud("cf-ws", &best, run)
	if e != nil || !slices.Equal(ports, []int{2087}) {
		t.Fatal(ports)
	}
	ports = nil
	_, e = bestCloud("cf-grpc", nil, run)
	if e == nil || !slices.Equal(ports, []int{443}) {
		t.Fatal(ports)
	}
}
func TestAutoEdgeFirewall(t *testing.T) {
	for _, backend := range []string{"firewalld", "iptables", "nft"} {
		root := filepath.Join(t.TempDir(), "revlink-v42-portal-0123456789ab")
		if err := os.Mkdir(root, 0700); err != nil {
			t.Fatal(err)
		}
		active := map[string]bool{}
		calls := 0
		fw := firewall{root, backend, func(bin string, args ...string) (string, error) {
			line := strings.Join(args, " ")
			calls++
			if strings.Contains(line, "list chain") {
				out := ""
				for k := range active {
					out += fmt.Sprintf("comment %s # handle 5\\n", k)
				}
				return out, nil
			}
			if strings.Contains(line, "delete rule") {
				return "", nil
			}
			if !strings.Contains(line, "8443") || strings.Contains(line, "0.0.0.0/0") {
				t.Fatal(line)
			}
			if strings.Contains(line, "--query") {
				return "no", errors.New("missing")
			}
			if strings.Contains(line, "-C INPUT") {
				if len(active) > 0 {
					return "", nil
				}
				return "Bad rule", errors.New("missing")
			}
			active[args[len(args)-1]] = true
			return "", nil
		}}
		if _, e := fw.apply(rule{backend, "0.0.0.0/0", "tcp", 8443, 8443}, true); e == nil || calls != 0 {
			t.Fatal("invalid prefix accepted")
		}
		off := permitCloud(context.WithValue(context.Background(), fwKey{}, fw), 8443)
		files, _ := os.ReadDir(root)
		if len(files) == 0 {
			t.Fatal(backend, "no rules")
		}
		off()
		n := calls
		off()
		files, _ = os.ReadDir(root)
		if len(files) != 0 || calls != n {
			t.Fatal("cleanup", backend)
		}
	}
}
