package main

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

func greEnds(pin string) (string, string, string, string) {
	b, e := hex.DecodeString(pin)
	if e != nil || len(b) != 32 {
		return "", "", "", ""
	}
	prefix := fmt.Sprintf("169.254.%d.", int(b[4])%254+1)
	x := int(b[5]%64) * 4
	return prefix + strconv.Itoa(x+1), prefix + strconv.Itoa(x+2), "rv" + pin[:10], strconv.FormatUint(uint64((binary.BigEndian.Uint32(b[:4])&0x7fffffff)|1), 10)
}
func ipRun(args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	b, e := exec.CommandContext(ctx, "ip", args...).CombinedOutput()
	if e != nil {
		return fmt.Errorf("ip %s: %v %s", args[0], e, strings.TrimSpace(string(b)))
	}
	return nil
}
func nativeLink(m string) bool { return m == "gre" || m == "ipip" }

type nativeLease struct {
	peer, kind string
	iran       bool
	refs       int
	close      func()
}

var leaseMu sync.Mutex
var leases = map[string]*nativeLease{}

func greStart(pin, remote string, iran bool, kind string) (func(), error) {
	leaseMu.Lock()
	defer leaseMu.Unlock()
	l := leases[pin]
	if l == nil {
		close, e := greCreate(pin, remote, iran, kind)
		if e != nil {
			return func() {}, e
		}
		l = &nativeLease{remote, kind, iran, 0, close}
		leases[pin] = l
	} else if l.peer != remote || l.kind != kind || l.iran != iran {
		return func() {}, errors.New("native interface busy")
	}
	l.refs++
	return sync.OnceFunc(func() {
		leaseMu.Lock()
		defer leaseMu.Unlock()
		l.refs--
		if l.refs == 0 {
			delete(leases, pin)
			l.close()
		}
	}), nil
}
func nativeKind(s selection) string {
	if nativeLink(s.Mode) {
		return s.Mode
	}
	for _, x := range s.Group {
		if nativeLink(x.Mode) {
			return x.Mode
		}
	}
	return ""
}
func greCreate(pin, remote string, iran bool, kind string) (func(), error) {
	off := func() {}
	if kind == "" {
		kind = "gre"
	}
	if !nativeLink(kind) {
		return off, errors.New("invalid native link")
	}
	if kind == "ipip" && os.Getenv("REVLINK_NO_IPIP") == "1" {
		return off, errors.New("IPIP disabled locally")
	}
	if kind == "gre" && os.Getenv("REVLINK_NO_GRE") == "1" {
		return off, errors.New("GRE disabled locally")
	}
	if !goodIP(remote) || localIP(remote) {
		return off, errors.New("native link requires a distinct IPv4 peer")
	}
	a, b, name, key := greEnds(pin)
	if name == "" {
		return off, errors.New("invalid GRE id")
	}
	if iran {
		a, b = b, a
	}
	c, e := net.Dial("udp4", net.JoinHostPort(remote, "9"))
	if e != nil {
		return off, e
	}
	local := c.LocalAddr().(*net.UDPAddr).IP.String()
	c.Close()
	if net.ParseIP(local).IsPrivate() {
		return off, errors.New("native link requires directly routed IPv4")
	}
	alias := "revlink42-" + pin
	if dev, e := net.InterfaceByName(name); e == nil {
		if readText("/sys/class/net/"+name+"/ifalias") != alias {
			return off, errors.New("native interface name in use")
		}
		if ips, e := dev.Addrs(); e == nil {
			for _, v := range ips {
				if strings.HasPrefix(v.String(), a+"/") && greRoute(b, kind, name) {
					return greCleanup(name, alias), nil
				}
			}
		}
		return off, errors.New("incomplete existing native device. Inspect " + name)
	}
	if localIP(a) || localIP(b) {
		return off, errors.New("native addresses already in use")
	}
	args := []string{"tunnel", "add", name, "mode", kind, "local", local, "remote", remote, "ttl", "64"}
	if kind == "gre" {
		args = append(args, "key", key)
	}
	if e = ipRun(args...); e != nil {
		return off, e
	}
	if e = ipRun("link", "set", "dev", name, "alias", alias); e != nil {
		ipRun("tunnel", "del", name)
		return off, e
	}
	cleanup := greCleanup(name, alias)
	for _, cmd := range [][]string{{"addr", "add", a + "/30", "dev", name}, {"link", "set", "dev", name, "mtu", "1400", "up"}} {
		if e = ipRun(cmd...); e != nil {
			cleanup()
			return off, e
		}
	}
	if !greRoute(b, kind, name) {
		cleanup()
		return off, errors.New("native route not ready")
	}
	return cleanup, nil
}
func greCleanup(name, alias string) func() {
	return func() {
		if readText("/sys/class/net/"+name+"/ifalias") == alias {
			if e := ipRun("tunnel", "del", name); e != nil {
				log.Print(e)
			}
		}
	}
}
