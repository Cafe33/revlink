package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type bridgeContextKey struct{}
type bridgeConfig struct {
	Key        []byte
	Pin, Local string
	Probe      bool
}

func (p pair) reverseAddr(mode string) string {
	ip := "0.0.0.0"
	if nativeLink(mode) {
		_, ip, _, _ = greEnds(p.Pin)
	}
	return net.JoinHostPort(ip, strconv.Itoa(p.port(mode, true)))
}
func (p pair) launch(ctx context.Context, s selection, root, host string) (*live, error) {
	if len(s.Group) > 0 {
		return p.launchGroup(ctx, s, root, host)
	}
	if s.Reverse && cloudMode(s.Mode) {
		if e := p.checkReverseEdge(s); e != nil {
			return nil, e
		}
		return p.runChosen(ctx, s, root, host)
	}
	if s.Edge != 0 {
		return p.launchEdge(ctx, s, root, host)
	}
	if !nativeLink(s.Mode) {
		return p.runChosen(ctx, s, root, host)
	}
	cleanup, e := greStart(p.Pin, s.Peer, false, s.Mode)
	if e != nil {
		return nil, e
	}
	p.GRE, _, _, _ = greEnds(p.Pin)
	inner, e := p.runChosen(ctx, s, root, host)
	if e != nil {
		cleanup()
		return nil, e
	}
	wrapped := &live{inner.stop, make(chan error, 1)}
	go func() { e := <-inner.done; cleanup(); wrapped.done <- e }()
	return wrapped, nil
}

func reverseCloudHandshakeWait(s selection) time.Duration {

	return 18 * time.Second
}

func (p pair) runReverse(ctx context.Context, s selection, root, host string) (*live, error) {
	if len(s.Pin) != 64 || s.Peer == "" {
		return nil, errors.New("missing Iran pin or peer")
	}
	if _, e := normalizeSNI(s.SNI); e != nil {
		return nil, e
	}
	probe := len(s.Ports) == 0
	ports := formatPorts(s.Ports)
	pool := "32"
	if probe {
		ports = "1"
		pool = "1"
		if s.Capacity {
			pool = "33"
		}
	}
	key, e := base64.RawURLEncoding.DecodeString(s.Session)
	if e != nil || len(key) != 32 {
		return nil, errors.New("invalid reverse key")
	}
	peer := s.Peer
	if nativeLink(s.Mode) {
		_, peer, _, _ = greEnds(p.Pin)
	}
	addr := net.JoinHostPort(peer, strconv.Itoa(p.port(s.Mode, true)))
	if cloudMode(s.Mode) {
		if err := p.checkReverseEdge(s); err != nil {
			return nil, err
		}
		addr = net.JoinHostPort(s.SNI, strconv.Itoa(s.Edge))
	}
	ctx, stop := context.WithCancel(context.WithValue(ctx, bridgeContextKey{}, bridgeConfig{key, s.Pin, host, probe}))
	var ready chan error
	wait := 60 * time.Millisecond
	if probe && cloudMode(s.Mode) {
		ready = make(chan error, 1)
		ctx = context.WithValue(ctx, reverseReadyKey{}, ready)
		wait = reverseCloudHandshakeWait(s)
	}
	run := &live{stop, make(chan error, 1)}
	go func() {
		run.done <- bridge(ctx, []string{"--connect", addr, "--dir", filepath.Join(root, "keys"), "--ports", ports, "--sni", s.SNI, "--transport", s.Mode, "--pool", pool})
	}()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		run.close()
		return nil, ctx.Err()
	case e := <-run.done:
		stop()
		if e == nil {
			e = errors.New("early exit")
		}
		return nil, e
	case err := <-ready:
		if err != nil {
			run.close()
			return nil, err
		}
		return run, nil
	case <-timer.C:
		if ready != nil {
			run.close()
			return nil, fmt.Errorf("reverse Cloudflare handshake timed out after %s", wait)
		}
		return run, nil
	}
}
func socketMeasure(path, mode string, ticks byte) (sample, error) {
	return socketMeasureCtx(context.Background(), path, mode, ticks)
}
func socketMeasureCtx(ctx context.Context, path, mode string, ticks byte) (sample, error) {
	r := sample{Mode: mode, Path: label(mode), Reverse: true}
	if ticks == 71 || ticks == 72 || ticks == screenTick {
		return parallelCapacity(r, ticks, func() (net.Conn, error) {
			c, e := net.DialTimeout("unix", path, time.Second)
			if e != nil {
				return nil, e
			}
			context.AfterFunc(ctx, func() { c.Close() })
			c.SetDeadline(time.Now().Add(20 * time.Second))
			if e = putByte(c, 33); e != nil {
				c.Close()
				return nil, e
			}
			return c, nil
		})
	}
	c, e := net.DialTimeout("unix", path, time.Second)
	if e != nil {
		return r, e
	}
	defer c.Close()
	defer context.AfterFunc(ctx, func() { c.Close() })()
	c.SetDeadline(time.Now().Add(29 * time.Second))
	if e = putByte(c, 33); e != nil {
		return r, e
	}
	return exchange(c, r, ticks)
}
func (p pair) reverseTest(ctx context.Context, mode, name, root string, ticks byte, cfPort ...int) (sample, error) {
	r := sample{Mode: mode, Path: label(mode), Reverse: true}
	edge := 0
	if len(cfPort) > 0 {
		edge = cfPort[0]
	}
	sock := filepath.Join(root, "r.sock")
	keys := filepath.Join(root, "keys")
	if p.Split && publicIran(p.IP) && edge == 0 {
		trialCtx, release := trialFirewall(ctx)
		defer release()
		ctx = trialCtx
	}
	ctx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		args := []string{"--reality-sni", name, "--dir", keys, "--transport", mode, "--link", reverseEndpoint(p, mode, edge), "--control", sock, "--ports", "1", "--probe-only"}
		if edge > 0 {
			args = append(args, "--cf-origin", name)
		} else if p.Split && publicIran(p.IP) {
			args = append(args, "--fw-peer", p.IP, "--fw-pin", p.Pin)
		}
		done <- portal(ctx, args)
	}()
	defer func() { stop(); <-done }()
	wait := 3 * time.Second
	if edge > 0 {
		wait = 30 * time.Second
	}
	until := time.Now().Add(wait)
	for {
		if ctx.Err() != nil {
			return r, ctx.Err()
		}
		select {
		case e := <-done:
			done <- e
			return r, fmt.Errorf("Iran listener: %v", e)
		default:
		}
		if _, e := os.Stat(sock); e == nil {
			break
		}
		if time.Now().After(until) {
			return r, errors.New("listener timeout")
		}
		time.Sleep(25 * time.Millisecond)
	}
	s := selection{
		Capacity:   ticks == 71 || ticks == 72 || ticks == screenTick,
		CloudScout: edge > 0 && (ticks == cloudScoutTicks || ticks == liteTick),
		Mode:       mode, Edge: edge, Reverse: true, SNI: name,
		Pin: readText(filepath.Join(keys, "pin.txt")), Session: readText(filepath.Join(keys, "token")),
	}
	if edge > 0 {
		defer func() {
			// Independent cleanup: cancellation must not leave a remote test active.
			clean, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = p.callCtx(clean, selection{Mode: "pause"})
		}()
	}
	if e := p.callCtx(ctx, s); e != nil {
		return r, e
	}
	return socketMeasureCtx(ctx, sock, mode, ticks)
}
func (p pair) testDirection(mode, name, root string, reverse bool) (sample, error) {
	return p.testDirectionCtx(context.Background(), mode, name, root, reverse)
}
func (p pair) testDirectionCtx(ctx context.Context, mode, name, root string, reverse bool) (sample, error) {
	if nativeLink(mode) {
		cleanup, e := greStart(p.Pin, p.IP, true, mode)
		if e != nil {
			return sample{}, e
		}
		defer cleanup()
		p.GRE, _, _, _ = greEnds(p.Pin)
	}
	if reverse {
		return p.reverseTest(ctx, mode, name, root, p.ticks(20))
	}
	if e := p.call(selection{Mode: mode, SNI: name}); e != nil {
		return sample{}, e
	}
	key, _ := base64.RawURLEncoding.DecodeString(p.Token)
	return measure(ctx, mode, p.addr(mode), name, p.Pin, key, p.ticks(20))
}
func direction(b bool) string {
	if b {
		return "Reverse"
	}
	return "Direct"
}

type startData struct {
	IP, Pin, Mode string
	Args          []string
}

func entry42(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return errors.New("expected entry configuration")
	}
	var st startData
	if e := json.Unmarshal([]byte(readText(args[0])), &st); e != nil {
		return e
	}
	cleanup, e := greStart(st.Pin, st.IP, true, st.Mode)
	if e != nil {
		return e
	}
	defer cleanup()
	if len(st.Args) < 2 {
		return errors.New("empty entry config")
	}
	if st.Args[0] == "portal" {
		return portal(ctx, st.Args[1:])
	}
	return dialDirect(ctx, st.Args[1:])
}
func icmpReport(ip string) string {
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	cmd := exec.CommandContext(ctx, "ping", "-4", "-n", "-q", "-c", "4", "-i", "0.25", "-W", "1", ip)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	b, _ := cmd.Output()
	out := []string{}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.Contains(line, "packet loss") || strings.Contains(line, "min/avg/max") {
			out = append(out, line)
		}
	}
	if len(out) == 0 {
		return "unavailable"
	}
	return strings.Join(out, " | ")
}
