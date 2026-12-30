package main

import (
	"bufio"
	"bytes"
	"log"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestSpareLife455(t *testing.T) {
	seen := map[time.Duration]bool{}
	for i := range uint64(16) {
		d := spareLife("reality", i)
		if d < 37*time.Second || d > idleLifetime || seen[d] {
			t.Fatal(d)
		}
		seen[d] = true
		if spareLife("tcp", i) != idleLifetime {
			t.Fatal("changed TCP lifetime")
		}
	}
}
func TestConsole455(t *testing.T) {
	if os.Getenv("RV455_SUB") == "preview" {
		os.Args = []string{"revlink", "preview"}
		main()
		log.Print("Resources active=0")
		return
	}
	for _, s := range []string{"bridge", "portal", "group-entry", "agent", "entry", "direct-client", "direct-server"} {
		if interactiveCommand([]string{"rv", s}) {
			t.Fatal(s)
		}
	}
	if !interactiveCommand([]string{"rv"}) || !interactiveCommand([]string{"rv", "menu"}) {
		t.Fatal("menu logging")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestConsole455$")
	cmd.Env = append(os.Environ(), "RV455_SUB=preview")
	cmd.Stdin = strings.NewReader("\n7\n")
	out, e := cmd.CombinedOutput()
	if e != nil || bytes.Contains(out, []byte("Resources active=")) || bytes.Contains(out, []byte("Enter one of")) || !bytes.Contains(out, []byte("4.5.40")) {
		t.Fatalf("%s %v", out, e)
	}
	r := menuReader{input: bufio.NewScanner(strings.NewReader("abc\n2\n"))}
	if i, e := r.choice("test", "a", "b"); i != 2 || e != nil {
		t.Fatal(i, e)
	}
}
