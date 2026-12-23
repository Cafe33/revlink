package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

func reverseEndpoint(p pair, mode string, edge int) string {
	if cloudMode(mode) {
		return net.JoinHostPort("0.0.0.0", strconv.Itoa(edge))
	}
	return p.reverseAddr(mode)
}
func (p pair) checkReverseEdge(s selection) error {
	n, e := domain(s.SNI)
	if e != nil || n != s.SNI || n != p.IranCF || !p.Split || p.cloud() || !s.Reverse || !allowedEdge(s.Mode, strconv.Itoa(s.Edge)) {
		return errors.New("reverse Cloudflare route does not match Kharej pairing")
	}
	for _, port := range s.Ports {
		if port == s.Edge {
			return errors.New("Iran origin port reserved")
		}
	}
	return nil
}

func startReverseOrigin(ctx context.Context, mode, addr, name, keys string, probe bool) (context.Context, func(), error) {
	n, e := domain(name)
	_, port, err := net.SplitHostPort(addr)
	if e != nil || err != nil || !allowedEdge(mode, port) {
		return nil, nil, errors.New("invalid Iran HTTPS origin")
	}
	pn, _ := strconv.Atoi(port)
	ln, e := net.Listen("tcp4", addr)
	if e != nil {
		return nil, nil, e
	}
	if ctx.Value(fwKey{}) == nil {
		root := filepath.Dir(keys)
		if probe {
			rec, e := newRecord("bridge", "")
			if e != nil {
				ln.Close()
				return nil, nil, e
			}
			root = filepath.Join(root, rec.Name)
			if e = os.Mkdir(root, 0700); e != nil {
				ln.Close()
				return nil, nil, e
			}
		}
		if unitID.MatchString(filepath.Base(root)) {
			ctx = withFirewall(ctx, root)
		}
	}
	release := permitCloud(ctx, pn)
	next, closeServer := serveReverseOrigin(ctx, n, pn, edgeOnly{ln})
	return next, func() { closeServer(); release() }, nil
}

func serveReverseOrigin(ctx context.Context, n string, port int, ln net.Listener) (context.Context, func()) {
	h := newHub(n)
	h.control.port = port
	h.control.Close()
	ctx, cancel := context.WithCancel(context.WithValue(ctx, cfKey{}, h))
	srv := &http.Server{Handler: h, HTTP2: h2Settings(), TLSConfig: h.originTLS(), ReadHeaderTimeout: 6 * time.Second, IdleTimeout: 90 * time.Second}
	done := make(chan struct{})
	go func() { defer close(done); defer cancel(); _ = srv.ServeTLS(ln, "", "") }()
	return ctx, func() { cancel(); srv.Close(); ln.Close(); <-done }
}

type reverseReadyKey struct{}

func reportReverseReady(ctx context.Context, err error) bool {
	ch, ok := ctx.Value(reverseReadyKey{}).(chan error)
	if ok {
		select {
		case ch <- err:
		default:
		}
	}
	return ok
}
