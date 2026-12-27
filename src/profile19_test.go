package main

import (
	"bufio"
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

func TestProfile19(t *testing.T) {
	t.Setenv("REVLINK_TEST", "")
	m := menuReader{input: bufio.NewScanner(strings.NewReader("6000\n"))}
	p := pair{IP: "192.0.2.1", Split: true}
	for _, host := range []string{"", "de.example.org"} {
		p.FallbackHost = host
		n, e := m.pairDomain(&p)
		if e != nil || n != host {
			t.Fatal(n, e)
		}
	}
	if n, _ := m.read(""); n != "6000" {
		t.Fatal("consumed input")
	}
	p.profile = m.testProfile()
	if p.ticks(20) != 4 || p.ticks(10) != 4 || p.ticks(0) != 0 {
		t.Fatal(p.profile)
	}
	m.toggleProfile()
	p.profile = m.testProfile()
	if p.ticks(20) != 20 || p.ticks(10) != 10 {
		t.Fatal(p.profile)
	}
	m.toggleProfile()
	if m.testProfile() != "Quick" {
		t.Fatal(m.profile)
	}
	old := tty
	defer func() { tty = old }()
	tty = true
	t.Setenv("NO_COLOR", "")
	if !strings.HasPrefix(gold(p.encode()), "\x1b[1;93m") {
		t.Fatal("color")
	}
	os.Setenv("NO_COLOR", "1")
	if gold(p.encode()) != p.encode() {
		t.Fatal("plain")
	}
}
func TestQuickTransfer19(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	a.SetDeadline(time.Now().Add(4 * time.Second))
	b.SetDeadline(time.Now().Add(4 * time.Second))
	ch := make(chan error, 1)
	go func() { ch <- sendBatch(a, 4) }()
	var trace rateTrace
	speed, e := receiveBatch(b, 4, &trace)
	if e != nil || speed <= 0 || <-ch != nil {
		t.Fatal(speed, e)
	}
}
