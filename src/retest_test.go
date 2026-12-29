package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRetestSaved(t *testing.T) {
	dir := t.TempDir()
	keys := filepath.Join(dir, "keys")
	if e := initKeys([]string{"--dir", keys}); e != nil {
		t.Fatal(e)
	}
	base, e := freshSplit()
	if e != nil {
		t.Fatal(e)
	}
	p := pair{IP: "192.0.2.1", Iran: "198.51.100.1", Base: base, Split: true, Token: readText(filepath.Join(keys, "token")), Pin: readText(filepath.Join(keys, "pin.txt")), Until: 1}
	s := selection{Mode: "tcp", Session: base64.RawURLEncoding.EncodeToString(make([]byte, 32))}
	if e = p.saveRoute(dir, &s); e != nil {
		t.Fatal(e)
	}
	if _, e = decodePair(p.encode()); e == nil {
		t.Fatal("expired code allowed")
	}
	c, e := storedRoute(dir)
	if e != nil {
		t.Fatal(e)
	}
	p.Iran = ""
	p.IP = "127.0.0.1"
	p.Until = time.Now().Unix() + 30
	c.IP = p.IP
	c.Iran = ""
	b, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer b.Close()
	s.Ports = []int{b.Addr().(*net.TCPAddr).Port}
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), bindKey{}, "127.0.0.1"))
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- runAgent(ctx, p, dir, p.IP) }()
	time.Sleep(140 * time.Millisecond)
	if e = p.call(s); e != nil {
		t.Fatal(e)
	}
	time.Sleep(120 * time.Millisecond)
	if p.call(selection{Mode: "pause"}) == nil {
		t.Fatal("old code accepted")
	}
	added := 6001
	for p.reserved(added) || added == s.Ports[0] {
		added++
	}
	more := []int{s.Ports[0], added}
	edit := selection{Mode: "port-edit", Ports: s.Ports, Session: formatPorts(more)}
	if c.call(edit) == nil {
		t.Fatal("unapproved target accepted")
	}
	if e = persist(filepath.Join(dir, "approved-ports.json"), []int{added}); e != nil {
		t.Fatal(e)
	}
	if e = c.call(edit); e != nil {
		t.Fatal(e)
	}
	if e = c.call(edit); e != nil {
		t.Fatal("retry", e)
	}
	if e = c.call(selection{Mode: "port-edit", Ports: more, Session: formatPorts(s.Ports)}); e != nil {
		t.Fatal(e)
	}
	for i := range 2 {
		q := c
		if e = q.renewRoute(); e != nil {
			t.Fatal(i, e)
		}
		if q.call(selection{Mode: "tcp", Ports: []int{22}}) == nil {
			t.Fatal("ports changed")
		}
		if e = q.call(selection{Mode: "wss"}); e != nil {
			t.Fatal(e)
		}
		key, _ := base64.RawURLEncoding.DecodeString(p.Token)
		if _, e = measure(ctx, "wss", q.addr("wss"), "", p.Pin, key, 1); e != nil {
			t.Fatal(e)
		}
		if e = q.call(selection{Mode: "pause"}); e != nil {
			t.Fatal(e)
		}
		if i == 0 {
			if _, e = measure(ctx, "tcp", p.addr("tcp"), "", p.Pin, make([]byte, 32), 0); e != nil {
				t.Fatal(e)
			}
			continue
		}
		s.Mode = "wss"
		if e = q.call(s); e != nil {
			t.Fatal(e)
		}
		if e = q.call(selection{Mode: "finalize"}); e != nil {
			t.Fatal(e)
		}
		if e = q.call(selection{Mode: "finalize"}); e != nil {
			t.Fatal("commit retry", e)
		}
		if !strings.Contains(readText(filepath.Join(dir, "selected.json")), "wss") {
			t.Fatal("not saved")
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(4 * time.Second):
		t.Fatal("cleanup")
	}
}
func TestRouteControls(t *testing.T) {
	x := demoPanelRows()[0]
	ports, e := replacementPorts(x.rec)
	if e != nil || len(ports) != 2 {
		t.Fatal(e, ports)
	}
	x.rec.Entry = false
	if _, e = replacementPorts(x.rec); e == nil {
		t.Fatal("role")
	}
	m := menuReader{input: bufio.NewScanner(strings.NewReader("n\np\n10\n"))}
	rows := make([]sample, 13)
	rows[9].Mode = "ws"
	s, ok, e := m.chooseRank(rows, nil, nil, false)
	if e != nil || !ok || s.Mode != "ws" {
		t.Fatal(e)
	}
	var got []string
	e = swapRoute("old", true, func(args ...string) error { got = append(got, strings.Join(args, " ")); return nil }, func(next *string) error { *next = "new"; return errors.New("failed") })
	if e == nil || strings.Join(got[len(got)-2:], "|") != "start old|is-active --quiet old" {
		t.Fatal(got)
	}
}

func TestSavedReplacementRollback(t *testing.T) {
	var calls []string
	err := swapRoute("active.service", true, func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}, func(next *string) error {
		*next = "replacement.service"
		return errors.New("replacement probe failed")
	})
	want := "stop active.service|disable --now replacement.service|enable active.service|start active.service|is-active --quiet active.service"
	if err == nil || strings.Join(calls, "|") != want {
		t.Fatalf("err=%v calls=%v", err, calls)
	}
}

func TestMemberLookup528(t *testing.T) {
	key := make([]byte, 32)
	key[0] = 1
	member := selection{Mode: "https", Session: base64.RawURLEncoding.EncodeToString(key)}
	active := selection{DataBase: 23180, Compact: true, Group: []selection{{Mode: "https", Session: base64.RawURLEncoding.EncodeToString(make([]byte, 32))}, member}}
	query := selection{Mode: "member-port", Session: sharedID(key), MemberMode: "https"}
	p := pair{Base: 51932, Split: true}
	if got := memberPort(p, active, query); got.Note != "23182" {
		t.Fatal(got)
	}
	active.Group[1].Reverse = true
	if got := memberPort(p, active, query); got.Error == "" {
		t.Fatal("reverse selected")
	}
	active.Group[1].Reverse = false
	query.MemberMode = "tcp"
	if got := memberPort(p, active, query); got.Error == "" {
		t.Fatal("wrong protocol selected")
	}
}

func TestRetestRemovesOldUnitOnlyAfterConfirmedReplacement(t *testing.T) {
	old, next := "old", "new.service"
	for _, failFinish := range []bool{false, true} {
		var calls []string
		ctl := func(args ...string) error {
			calls = append(calls, strings.Join(args, " "))
			return nil
		}
		got, err := replaceRoute(old, true, ctl, func(name string) error {
			calls = append(calls, "remove "+name)
			return nil
		}, func(unit *string) error {
			*unit = next
			return nil
		}, func() error {
			calls = append(calls, "confirm "+next)
			if failFinish {
				return errors.New("confirmation failed")
			}
			return nil
		})
		joined := strings.Join(calls, "\n")
		if failFinish {
			if err == nil || got != "" || strings.Contains(joined, "remove ") || !strings.Contains(joined, "start old.service") {
				t.Fatalf("rollback: replacement=%q error=%v calls=%v", got, err, calls)
			}
		} else if err != nil || got != "new" || !strings.HasSuffix(joined, "confirm new.service\nremove old") {
			t.Fatalf("replacement=%q error=%v calls=%v", got, err, calls)
		}
	}
}
