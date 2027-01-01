package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"
)

type sharedKey struct{}
type registration struct{ Host, Mode, ID string }

func sharedID(token []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(append([]byte("revlink-route-v1:"), token...)))[:32]
}
func (r registration) path(dir string) string { return filepath.Join(dir, r.ID+".sock") }

type sharedMux struct {
	sync.RWMutex
	routes   map[registration]*edgeHub
	retiring bool
}

func (m *sharedMux) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host := r.Host
	if n, _, e := net.SplitHostPort(host); e == nil {
		host = n
	}
	host, e := domain(host)
	if e != nil {
		http.NotFound(w, r)
		return
	}
	mode := "cf-ws"
	switch r.URL.Path {
	case rpcPath:
		mode = "cf-grpc"
	case "/link":
	default:
		http.NotFound(w, r)
		return
	}
	id, valid := sharedRouteSelector(r, mode)
	if !valid {
		w.Header().Set("X-Revlink-Error", "invalid-route-selector")
		http.NotFound(w, r)
		return
	}
	key := registration{host, mode, id}
	m.RLock()
	h := m.routes[key]
	// An older peer can only be routed if the hostname and mode are unambiguous.
	if key.ID == "" {
		for k, v := range m.routes {
			if k.Host == host && k.Mode == mode {
				if h != nil {
					h = nil
					break
				}
				h = v
			}
		}
	}
	m.RUnlock()
	if h == nil {
		w.Header().Set("X-Revlink-Error", "route-not-registered")
		http.NotFound(w, r)
		return
	}
	h.ServeHTTP(w, r)
}

// The route ID is only a selector. Retain the existing header and allow
// the same opaque ID in the WSS query when an intermediary omits the header.
// Inner TLS certificate and token authentication are unchanged.
func validRouteSelector(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, ch := range id {
		if !(ch >= '0' && ch <= '9' || ch >= 'a' && ch <= 'f') {
			return false
		}
	}
	return true
}
func sharedRouteSelector(r *http.Request, mode string) (string, bool) {
	h := r.Header.Values("X-Revlink-Route")
	if len(h) > 1 {
		return "", false
	}
	id := r.Header.Get("X-Revlink-Route")
	if id != "" && !validRouteSelector(id) {
		return "", false
	}
	if mode == "cf-ws" {
		q, ok := r.URL.Query()["rvroute"]
		if ok {
			if len(q) != 1 || !validRouteSelector(q[0]) || id != "" && id != q[0] {
				return "", false
			}
			id = q[0]
		}
	}
	return id, true
}

func (m *sharedMux) register(parent context.Context, c net.Conn, dir string) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	var k registration
	if json.NewDecoder(io.LimitReader(c, 1024)).Decode(&k) != nil {
		return
	}
	n, e := domain(k.Host)
	if e != nil || n != k.Host || !cloudMode(k.Mode) || !validRouteSelector(k.ID) {
		return
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	h := newHub(n)
	h.control.Close()
	h.mode = k.Mode
	q := newQueue()
	h.data = q
	m.Lock()
	if m.retiring || m.routes[k] != nil {
		m.Unlock()
		return
	}
	m.routes[k] = h
	m.Unlock()
	defer func() { m.Lock(); delete(m.routes, k); m.Unlock(); q.Close() }()
	if _, e = c.Write([]byte{1}); e != nil {
		return
	}
	c.SetDeadline(time.Time{})
	defer context.AfterFunc(ctx, func() { c.Close() })()
	go func() {
		for {
			a, e := q.Accept()
			if e != nil {
				return
			}
			go func(a net.Conn) {
				defer a.Close()
				b, e := net.DialTimeout("unix", k.path(dir), 2*time.Second)
				if e != nil {
					return
				}
				defer b.Close()
				relay(ctx, a, b, 0, nil, nil)
			}(a)
		}
	}()
	io.Copy(io.Discard, c)
}
func (m *sharedMux) config() *tls.Config {
	cfg := newHub("").originTLS()
	get := cfg.GetCertificate
	cfg.GetCertificate = func(ch *tls.ClientHelloInfo) (*tls.Certificate, error) {
		host, e := domain(ch.ServerName)
		if e != nil {
			return nil, e
		}
		m.RLock()
		found := false
		for k := range m.routes {
			if k.Host == host {
				found = true
				break
			}
		}
		m.RUnlock()
		if !found {
			return nil, errors.New("unregistered hostname")
		}
		return get(ch)
	}
	return cfg
}
func sharedDir(port int) string { return "/run/revlink-cf-" + strconv.Itoa(port) }
func runShared(ctx context.Context, args []string) error {
	if len(args) != 1 || !allowedEdge("cf-ws", args[0]) {
		return errors.New("invalid origin port")
	}
	port, _ := strconv.Atoi(args[0])
	dir := sharedDir(port)
	if e := os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	ln, e := linkTCP("0.0.0.0:" + args[0])
	if e != nil {
		return e
	}
	defer ln.Close()
	root := filepath.Join(dir, fmt.Sprintf("revlink-v42-bridge-%012x", port))
	if e = os.MkdirAll(root, 0700); e != nil {
		return e
	}
	release := permitNetworks(withFirewall(ctx, root), port, reverseNets)
	defer release()
	ctl := filepath.Join(dir, "control")
	os.Remove(ctl)
	l, e := net.Listen("unix", ctl)
	if e != nil {
		return e
	}
	defer l.Close()
	m := &sharedMux{routes: make(map[registration]*edgeHub)}
	srv := &http.Server{Handler: m, TLSConfig: m.config(), HTTP2: h2Settings(), ReadHeaderTimeout: 6 * time.Second, IdleTimeout: 90 * time.Second}
	defer srv.Close()
	done := make(chan error, 2)
	go func() { done <- srv.ServeTLS(cdnOnly{ln}, "", "") }()
	go func() {
		for {
			c, e := l.Accept()
			if e != nil {
				done <- e
				return
			}
			go m.register(ctx, c, dir)
		}
	}()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	idle := 0
	for {
		select {
		case <-ctx.Done():
			return nil
		case e := <-done:
			return e
		case <-tick.C:
			m.Lock()
			if len(m.routes) == 0 {
				idle++
			} else {
				idle = 0
			}
			m.retiring = idle >= 3
			m.Unlock()
			if idle >= 3 {
				return nil
			}
		}
	}
}
func joinShared(ctx context.Context, port int, host, mode, id string) (context.Context, func(), error) {
	dir := sharedDir(port)
	if e := os.MkdirAll(dir, 0700); e != nil {
		return nil, nil, e
	}
	k := registration{host, mode, id}
	path := k.path(dir)
	if _, e := os.Lstat(path); e == nil {
		if c, e := net.DialTimeout("unix", path, time.Second); e == nil {
			c.Close()
			return nil, nil, errors.New("duplicate route")
		} else if errors.Is(e, syscall.ECONNREFUSED) {
			os.Remove(path)
		}
	}
	l, e := net.Listen("unix", path)
	if e != nil {
		return nil, nil, e
	}
	ctl := filepath.Join(dir, "control")
	c, e := net.DialTimeout("unix", ctl, time.Second)
	if e != nil {
		exe, err := os.Executable()
		if err != nil {
			l.Close()
			return nil, nil, err
		}
		p := strconv.Itoa(port)
		start, stop := context.WithTimeout(ctx, 25*time.Second)
		defer stop()
		deadline, _ := start.Deadline()
		out, err := exec.CommandContext(start, "systemd-run", "--collect", "--quiet", "--unit=revlink-cf-"+p, exe, "shared-origin", p).CombinedOutput()
		for start.Err() == nil {
			c, e = net.DialTimeout("unix", ctl, time.Second)
			if e == nil {
				break
			}
			if err != nil && len(out) > 0 && time.Until(deadline) < 18*time.Second {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if e != nil {
			l.Close()
			return nil, nil, fmt.Errorf("shared origin %s unavailable (%s), check journalctl -u revlink-cf-%s: %w", p, out, p, e)
		}
	}
	c, e = registerSharedRoute(ctx, c, k, func(cx context.Context) (net.Conn, error) {
		return (&net.Dialer{Timeout: time.Second}).DialContext(cx, "unix", ctl)
	})
	if e != nil {
		l.Close()
		return nil, nil, e
	}
	next, cancel := context.WithCancel(context.WithValue(ctx, sharedKey{}, l))
	closeAll := sync.OnceFunc(func() { cancel(); l.Close(); c.Close() })
	go func() { io.Copy(io.Discard, c); closeAll() }()
	context.AfterFunc(next, closeAll)
	return next, closeAll, nil
}

// A service restart can briefly overlap old registration cleanup.
// Do not delete a live socket or restart a listener used by other routes.
func registerSharedRoute(ctx context.Context, c net.Conn, k registration, dial func(context.Context) (net.Conn, error)) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var last error
	for {
		if err := ctx.Err(); err != nil {
			if c != nil {
				c.Close()
			}
			return nil, fmt.Errorf("origin registration %s unavailable: %w", k.Mode, errors.Join(last, err))
		}
		if c == nil {
			var err error
			c, err = dial(ctx)
			if err != nil {
				last = err
			}
		}
		if c != nil {
			until, _ := ctx.Deadline()
			t := time.Now().Add(time.Second)
			if until.Before(t) {
				t = until
			}
			c.SetDeadline(t)
			var ack [1]byte
			err := json.NewEncoder(c).Encode(k)
			if err == nil {
				_, err = io.ReadFull(c, ack[:])
			}
			if err == nil && ack[0] == 1 {
				c.SetDeadline(time.Time{})
				return c, nil
			}
			if err == nil {
				err = errors.New("origin refused route")
			}
			last = err
			c.Close()
			c = nil
		}
		timer := time.NewTimer(150 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
}
