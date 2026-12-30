package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// The customer port parser excludes 0. Only the local control socket selects it.
var speedSlots = make(chan struct{}, 36)

func speedTarget(c net.Conn, mode string) {
	defer c.Close()
	select {
	case speedSlots <- struct{}{}:
		defer func() { <-speedSlots }()
	default:
		putByte(c, targetBusy)
		return
	}
	c.SetDeadline(time.Now().Add(8 * time.Second))
	if putByte(c, targetOK) != nil {
		return
	}
	header := bufio.NewReader(io.LimitReader(c, 4096))
	if x, e := header.Peek(1); e == nil && x[0] == 33 {
		header.ReadByte()
		serveSampleBody(c, mode)
		return
	}
	r, e := http.ReadRequest(header)
	if e != nil || r.Method != "GET" || r.URL.Path != "/bench" {
		return
	}
	c.SetDeadline(time.Now().Add(50 * time.Second))
	if _, e = io.WriteString(c, "HTTP/1.1 200 OK\r\nX-RevLink-Transport: "+mode+"\r\nConnection: close\r\nContent-Type: application/octet-stream\r\n\r\n"); e != nil {
		return
	}
	go func() { var b [1]byte; c.Read(b[:]); c.SetWriteDeadline(time.Now()) }()
	data := probeBlock[1:]
	for {
		if _, e = c.Write(data); e != nil {
			return
		}
	}
}
func localControl(path string) (net.Listener, error) {
	if f, e := os.Lstat(path); e == nil {
		if f.Mode()&os.ModeSocket == 0 {
			return nil, errors.New("control path is not a socket")
		}
		c, err := net.DialTimeout("unix", path, time.Second)
		if err == nil {
			c.Close()
			return nil, errors.New("control already active")
		}
		if !errors.Is(err, syscall.ECONNREFUSED) {
			return nil, err
		}
		if err = os.Remove(path); err != nil {
			return nil, err
		}
	}
	l, e := net.Listen("unix", path)
	if e != nil {
		return nil, e
	}
	if e = os.Chmod(path, 0600); e != nil {
		l.Close()
		return nil, e
	}
	return l, nil
}
func (m *menuReader) speed() error {
	all, e := records()
	if e != nil {
		return e
	}
	var items []record
	var choices []string
	for _, r := range all {
		if r.Entry && serviceStatus(r.Name+".service") == "active" {
			items = append(items, r)
			choices = append(choices, r.Kind+" / "+r.Transport+" / "+r.Endpoint+" / "+r.Name)
		}
	}
	if len(items) == 0 {
		return errors.New("no active Iran entries here. Run Speed test on the Iran host with a managed entry")
	}
	i, e := m.choice("Select active tunnel (shares bandwidth)", append(choices, "Back")...)
	if e != nil || i > len(items) {
		return e
	}
	return m.speedFor(items[i-1])
}
func (m *menuReader) speedFor(item record) error {
	j, e := m.choice("Select load. This can consume several GB", "5 seconds, 1 stream", "15 seconds, 4 streams", "30 seconds, 4 streams", "RTT + download + upload (quick)", "Sustained down + up (up to 6s and 1 GiB per direction, both ends v4.4+)", "32 streams / 10s download + loaded RTT", "Cancel")
	if e != nil || j == 7 {
		return e
	}
	unlock, err := testLock()
	if err != nil {
		return err
	}
	defer unlock()
	if j == 6 {
		return runSpeed(context.Background(), item, 10, 32)
	}
	if j == 4 || j == 5 {
		ticks := byte(20)
		if j == 5 {
			ticks = 60
		}
		if item.Reverse {
			s, e := socketMeasure(filepath.Join(stateRoot, item.Name, "speed.sock"), item.Wire, ticks)
			if e == nil {
				printRow(s)
			}
			return e
		}
		keys := filepath.Join(stateRoot, item.Name, "keys")
		token, e := loadToken(filepath.Join(keys, "token"))
		if e != nil {
			return e
		}
		s, e := measure(context.Background(), item.Wire, item.Endpoint, item.Hostname, readText(filepath.Join(keys, "pin.txt")), token, ticks)
		if e != nil {
			return e
		}
		fmt.Println("Mode         Actual          RTT    Down Mbps    Up Mbps    Score")
		printRow(s)
		return nil
	}
	return runSpeed(context.Background(), item, []int{5, 15, 30}[j-1], []int{1, 4, 4}[j-1])
}
func runSpeed(ctx context.Context, item record, seconds, streams int) error {
	if !item.Entry || !unitID.MatchString(item.Name) || !strings.HasPrefix(item.Name, "revlink-v42-") {
		return errors.New("invalid entry")
	}
	fmt.Printf("Testing %s (%s) via its active link. Customer application excluded.\n", item.Name, item.Transport)
	return benchMax(ctx, []string{"--socket", filepath.Join(stateRoot, item.Name, "speed.sock"), "--streams", strconv.Itoa(streams), "--duration", fmt.Sprintf("%ds", seconds)})
}
