package main

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestTargetFirewall(t *testing.T) {
	line := "LISTEN 0 128 *:443 *:* users:((\"xray\",pid=12,fd=5))"
	if !xrayTarget(line, 443) || xrayTarget(line, 444) || xrayTarget(strings.Replace(line, "*:", "127.0.0.1:", 1), 443) || xrayTarget(strings.Replace(line, "xray", "sshd", 1), 443) {
		t.Fatal("target policy")
	}
	root := t.TempDir() + "/revlink-v42-portal-123456abcdef"
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	var actions []string
	f := firewall{root, "iptables", func(_ string, a ...string) (string, error) {
		if !strings.Contains(strings.Join(a, " "), "198.51.100.1/32 -p tcp --dport 443") {
			t.Fatal(a)
		}
		if a[2] == "-C" && len(actions) == 0 {
			return "Bad rule", os.ErrNotExist
		}
		if a[2] != "-C" {
			actions = append(actions, a[2])
		}
		return "", nil
	}}
	v := new(livePorts)
	if err := v.open(context.WithValue(context.Background(), fwKey{}, f), pair{Iran: "198.51.100.1"}, 443); err != nil {
		t.Fatal(err)
	}
	v.trim(nil)
	if strings.Join(actions, ",") != "-I,-D" {
		t.Fatal(actions)
	}
}
