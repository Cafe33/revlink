package main

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type pair struct {
	IP, GRE, Pin, Token string
	Base                int
	Until               int64
	Iran                string
	back                bool
	light               bool
	Split               bool `json:"Split,omitempty"`
	ctrl                int
	renew, domainName   string
	IranCF              string `json:",omitempty"`
	Compact             bool   `json:",omitempty"`
	lane                int
	FallbackHost        string `json:",omitempty"`
	FallbackPort        int    `json:",omitempty"`
	viaCF               bool
	profile             string
	tested              *[]routeStat
	IranCDN2            string `json:",omitempty"`
	CDNPair             bool   `json:",omitempty"`
	cdnControl          controlEndpoint
	cdnFast             bool
}
type activeKey struct{}
type selection struct {
	MemberMode     string `json:",omitempty"`
	Capacity       bool   `json:",omitempty"`
	CloudScout     bool   `json:",omitempty"`
	Callback       bool   `json:",omitempty"`
	Renew          string `json:",omitempty"`
	DataBase       int    `json:",omitempty"`
	Reverse        bool
	Peer, Pin, SNI string
	Session        string
	Mode           string
	Ports          []int
	Edge           int
	Group          []selection
	Compact        bool   `json:",omitempty"`
	CDNControlHost string `json:",omitempty"`
	CDNControlPort int    `json:",omitempty"`
}
type request struct {
	Key    string
	Select selection
}
type response struct{ Error, Note string }

func readText(f string) string { b, _ := os.ReadFile(f); return strings.TrimSpace(string(b)) }
func (p pair) encode() string {
	b, _ := json.Marshal(p)
	if p.Split && p.Compact {
		return "RV46." + base64.RawURLEncoding.EncodeToString(b)
	}
	if p.Split {
		return "RV45." + base64.RawURLEncoding.EncodeToString(b)
	}
	return "RV42." + base64.RawURLEncoding.EncodeToString(b)
}
func goodIP(s string) bool {
	a, e := netip.ParseAddr(s)
	return e == nil && a.Is4() && a.IsGlobalUnicast() && !a.IsLoopback()
}
func decodePair(s string) (pair, error) { return parseCode(s, false) }
func parseCode(s string, saved bool) (pair, error) {
	var p pair
	compact := strings.HasPrefix(s, "RV46.")
	if len(s) > 2048 || (!compact && !strings.HasPrefix(s, "RV45.") && !strings.HasPrefix(s, "RV42.")) {
		return p, errors.New("expected RV46, RV45 or RV42 code")
	}
	raw, e := base64.RawURLEncoding.DecodeString(s[5:])
	if e != nil {
		return p, e
	}
	if e = json.Unmarshal(raw, &p); e != nil {
		return p, e
	}
	if p.Compact != compact || p.Split != (compact || strings.HasPrefix(s, "RV45.")) || p.Split && !p.validSplit() {
		return p, errors.New("invalid port layout")
	}
	if p.FallbackHost != "" || p.FallbackPort != 0 {
		if !p.validFallback() {
			return p, errors.New("invalid pairing origin")
		}
	}
	if p.IranCDN2 != "" {
		n, err := domain(p.IranCDN2)
		if err != nil || n != p.IranCDN2 || p.IranCF == "" || n == p.IranCF {
			return p, errors.New("invalid second Iran CDN hostname")
		}
	}
	if p.CDNPair && (!p.Split || p.IranCF == "" || p.Iran == "") {
		return p, errors.New("invalid CDN pairing capability")
	}
	if p.IranCF != "" {
		n, err := domain(p.IranCF)
		if err != nil || n != p.IranCF || !p.Split {
			return p, errors.New("invalid Iran CDN hostname")
		}
	}
	hash, h := hex.DecodeString(p.Pin)
	key, k := base64.RawURLEncoding.DecodeString(p.Token)
	name, ne := domain(p.IP)
	cloudOK := (p.IP == "" || ne == nil && name == p.IP) && p.GRE == "" && allowedEdge("cf-ws", strconv.Itoa(p.Base))
	if h != nil || len(hash) != 32 || k != nil || len(key) != 32 || !cloudOK && (!goodIP(p.IP) || (p.GRE != "" && !goodIP(p.GRE)) || p.Base < 10000 || p.Base > 65532) {
		return p, errors.New("invalid pairing fields")
	}
	if p.Iran != "" && (!publicIran(p.Iran) || p.Iran == p.IP || p.Base > 65523 || p.cloud()) {
		return p, errors.New("invalid pairing addresses")
	}
	if !saved && time.Now().Unix() > p.Until {
		return p, errors.New("code expired. Create a new code")
	}
	return p, nil
}
func (p pair) addr(m string) string {
	if p.cloud() {
		return net.JoinHostPort(p.IP, strconv.Itoa(p.Base))
	}
	ip, port := p.IP, p.port(m, false)
	if m == "control" {
		port = p.Base
	}
	if nativeLink(m) {
		ip = p.GRE
	}
	return net.JoinHostPort(ip, strconv.Itoa(port))
}
func (p pair) call(s selection) error { return p.rpc(s, nil) }
func (p pair) rpc(s selection, reply *response) error {
	return p.rpcCtx(context.Background(), s, reply)
}
func (p pair) callCtx(ctx context.Context, s selection) error { return p.rpcCtx(ctx, s, nil) }
func (p pair) rpcCtx(ctx context.Context, s selection, reply *response) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.ctrl > 0 {
		s.DataBase = p.Base
		p.Base = p.ctrl
	}
	if p.renew != "" {
		s.Renew = p.renew
	}
	var c net.Conn
	var e error
	if p.cdnControl.Port > 0 {
		c, e = p.receiveCDNCtx(ctx, p.cdnControl)
	} else if p.viaCF {
		edge := pair{IP: p.FallbackHost, Base: p.FallbackPort, Pin: p.Pin}
		c, e = edge.controlDialCtx(ctx)
	} else if p.back {
		c, e = p.receiveCtx(ctx, clientTLS(p.Pin, ""))
	} else {
		c, e = p.controlDialCtx(ctx)
	}
	if e != nil {
		return e
	}
	defer c.Close()
	defer context.AfterFunc(ctx, func() { c.Close() })()
	wait := 16 * time.Second
	if s.Edge != 0 || len(s.Group) > 0 || s.Mode == "pause" {
		wait = 45 * time.Second
	}
	deadline := time.Now().Add(wait)
	if end, ok := ctx.Deadline(); ok && end.Before(deadline) {
		deadline = end
	}
	c.SetDeadline(deadline)
	if e = json.NewEncoder(c).Encode(request{p.Token, s}); e != nil {
		return e
	}
	var answer response
	if e = json.NewDecoder(io.LimitReader(c, 2048)).Decode(&answer); e != nil {
		return e
	}
	if s.Mode == "icmp-ping" {
		fmt.Println("ICMP Kharej -> Iran:", answer.Note)
	}
	if reply != nil {
		*reply = answer
	}
	if answer.Error != "" {
		return errors.New(answer.Error)
	}
	return nil
}
func persist(f string, v any) error {
	b, e := json.Marshal(v)
	if e != nil {
		return e
	}
	if e = os.WriteFile(f+".tmp", b, 0600); e != nil {
		return e
	}
	return os.Rename(f+".tmp", f)
}

type live struct {
	stop context.CancelFunc
	done chan error
}

func (l *live) close() {
	if l != nil {
		l.stop()
		<-l.done
	}
}
func (p pair) runChosen(ctx context.Context, s selection, root, host string) (*live, error) {
	if cloudMode(s.Mode) && s.Reverse {
		if err := p.checkReverseEdge(s); err != nil {
			return nil, err
		}
	} else if p.cloud() != cloudMode(s.Mode) || p.cloud() && s.Reverse {
		return nil, errors.New("route mismatch")
	}
	if !validMode(s.Mode) || nativeLink(s.Mode) && p.GRE == "" {
		return nil, errors.New("mode unavailable")
	}
	listen := net.JoinHostPort("0.0.0.0", strconv.Itoa(p.port(s.Mode, false)))
	if p.cloud() {
		p.IP = s.SNI
		listen = p.addr(s.Mode)
	}
	if nativeLink(s.Mode) {
		listen = p.addr(s.Mode)
	}
	args := []string{"--link", listen, "--transport", s.Mode, "--dir", filepath.Join(root, "keys"), "--target-host", host}
	if s.Mode == "reality" {
		args = append(args, "--reality-sni", s.SNI)
	}
	if len(s.Ports) == 0 {
		args = append(args, "--ports", "1", "--probe-only")
	} else {
		session, err := base64.RawURLEncoding.DecodeString(s.Session)
		if err != nil || len(session) != 32 || s.Session == p.Token {
			return nil, errors.New("fresh session key required")
		}
		ctx = context.WithValue(ctx, activeKey{}, session)
		if _, e := portList(s.Ports); e != nil {
			return nil, e
		}
		for _, v := range s.Ports {
			if p.reserved(v) {
				return nil, errors.New("reserved link port")
			}
		}
		args = append(args, "--ports", formatPorts(s.Ports))
	}
	if s.Reverse {
		return p.runReverse(ctx, s, root, host)
	}
	ctx, stop := context.WithCancel(ctx)
	l := &live{stop, make(chan error, 1)}
	ready := make(chan struct{})
	go func() { l.done <- servePrepared(ctx, args, ready) }()
	select {
	case <-ready:
		release := permit(ctx, p, s.Mode)
		result := &live{stop, make(chan error, 1)}
		go func() { e := <-l.done; release(); result.done <- e }()
		return result, nil
	case e := <-l.done:
		stop()
		if e == nil {
			e = errors.New("server stopped")
		}
		return nil, e
	case <-time.After(4 * time.Second):
		stop()
		return nil, errors.New("listener timeout")
	}
}
func agent(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("agent", flag.ContinueOnError)
	dir := fs.String("dir", "", "agent state")
	if e := fs.Parse(args); e != nil {
		return e
	}
	root := *dir
	var p pair
	if e := json.Unmarshal([]byte(readText(filepath.Join(root, "pair.json"))), &p); e != nil {
		return e
	}
	if p.Split {
		if !p.validSplit() {
			return errors.New("invalid port layout")
		}
		ctx = withFirewall(ctx, root)
	}
	host := readText(filepath.Join(root, "local-ip"))
	if !localIP(host) {
		// The server got a new address: follow it instead of failing on every restart.
		next, e := localRoute()
		if e != nil || next == host || !localIP(next) {
			return errors.New("backend address no longer assigned to this server")
		}
		log.Printf("Local address changed %s -> %s, updating tunnel", host, next)
		if e = os.WriteFile(filepath.Join(root, "local-ip"), []byte(next), 0600); e != nil {
			return e
		}
		if p.IP == host && publicIran(next) {
			p.IP = next
			if e = persist(filepath.Join(root, "pair.json"), p); e != nil {
				return e
			}
		}
		host = next
	}
	if p.cloud() {
		return serveOrigin(ctx, p, root, host)
	}
	return startIranAgent(ctx, p, root, host)
}
func runAgent(ctx context.Context, p pair, root, host string) error {
	ctx = context.WithValue(ctx, livePortsKey{}, &livePorts{})
	if p.validFallback() {
		next, closeOrigin, e := p.openFallback(ctx)
		if e == nil {
			ctx = next
			defer closeOrigin()
		} else {
			log.Printf("Cloudflare pairing disabled: %v", e)
		}
	}
	state := filepath.Join(root, "selected.json")
	if b, e := os.ReadFile(state); e == nil {
		var s selection
		if e = json.Unmarshal(b, &s); e != nil {
			return e
		}
		if p.Split && p.Iran != "" {
			s.Peer = p.Iran
		}
		data := p
		if s.DataBase > 0 && p.Split {
			data.Base = s.DataBase
		}
		if s.Compact && p.Split {
			data.Compact = true
		}
		l, e := data.launch(ctx, s, root, host)
		if e != nil {
			return e
		}
		return maintain(ctx, p, root, host, l, s)
	} else if !os.IsNotExist(e) {
		return e
	}
	return servePair(ctx, p, root, host)
}
func servePair(ctx context.Context, p pair, root, host string) error {
	cert, e := tls.LoadX509KeyPair(filepath.Join(root, "keys", "cert.pem"), filepath.Join(root, "keys", "key.pem"))
	if e != nil {
		return e
	}
	var l net.Listener
	if p.cloud() {
		h, ok := ctx.Value(cfKey{}).(*edgeHub)
		if !ok {
			return errors.New("missing origin")
		}
		l = h.control
	} else {
		l, e = net.ListenTCP("tcp4", &net.TCPAddr{Port: p.Base, IP: bindControl(ctx)})
	}
	if e != nil {
		return e
	}
	defer l.Close()
	release := permit(ctx, p, "control")
	defer release()
	defer closeOnCancel(ctx, l)()
	deadline := time.Unix(p.Until, 0)
	expire := time.AfterFunc(time.Until(deadline), func() { l.Close() })
	defer expire.Stop()
	cfg := &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}
	maint, _ := ctx.Value(maintenanceKey{}).(*maintenance)
	var active *live
	var staged selection
	var testBase int
	var idle <-chan time.Time
	var liveDone <-chan error
	if maint != nil {
		liveDone = maint.current.done
	}
	// On an authenticated replacement only, a fixed CF origin may have to
	// be released before its successor can bind. Keep the saved route until finalize.
	restore := func() error {
		if maint == nil || maint.current != nil {
			return nil
		}
		old := maint.config
		prior := p
		if p.Split && old.DataBase > 0 {
			prior.Base = old.DataBase
		}
		if p.Split && old.Compact {
			prior.Compact = true
		}
		run, err := prior.launch(ctx, old, root, host)
		if err != nil {
			return fmt.Errorf("restore previous origin: %w", err)
		}
		maint.current = run
		liveDone = run.done
		return nil
	}
	defer func() { active.close() }()
	// Bound TLS handshakes, serialize authenticated reconfiguration only.
	type incoming struct {
		c   net.Conn
		cmd selection
		cdn controlEndpoint
	}
	inputs := make(chan incoming)
	slots := make(chan struct{}, 12)
	handshake, finish := context.WithDeadline(ctx, deadline)
	defer finish()
	callbackCtx, stopOffer := context.WithCancel(handshake)
	defer stopOffer()
	handle := func(raw net.Conn) {
		c := tls.Server(raw, cfg)
		c.SetDeadline(time.Now().Add(6 * time.Second))
		var req request
		if json.NewDecoder(io.LimitReader(c, 8192)).Decode(&req) != nil || subtle.ConstantTimeCompare([]byte(req.Key), []byte(p.Token)) != 1 {
			c.Close()
			return
		}
		if maint != nil && !authorizedRenew(selection{Renew: req.Select.Renew}, p.renew, nil) {
			c.Close()
			return
		}
		if cb, ok := raw.(*cdnCallbackConn); ok {
			cb.authenticated.Store(true)
		}
		if edge, ok := raw.(*namedEdge); ok {
			req.Select.SNI = edge.name
		}
		select {
		case inputs <- incoming{c, req.Select, callbackEndpoint(raw)}:
		case <-handshake.Done():
			c.Close()
		}
	}
	go func() {
		defer close(inputs)
		var pending sync.WaitGroup
		defer pending.Wait()
		defer finish()
		if h, ok := ctx.Value(fallbackKey{}).(*edgeHub); ok {
			pending.Add(1)
			go func() {
				defer pending.Done()
				for {
					select {
					case <-handshake.Done():
						return
					case raw := <-h.control.in:
						select {
						case slots <- struct{}{}:
							pending.Add(1)
							go func() { defer pending.Done(); defer func() { <-slots }(); handle(raw) }()
						default:
							raw.Close()
						}
					}
				}
			}()
		}
		if p.Iran != "" && !p.cloud() && (maint == nil || maint.config.Callback) {
			pending.Add(1)
			go func() { defer pending.Done(); p.offer(callbackCtx, handle) }()
		}
		endpoints := p.controlEndpoints()
		if maint != nil {
			ep := controlEndpoint{maint.config.CDNControlHost, maint.config.CDNControlPort}
			endpoints = nil
			if p.validControlEndpoint(ep) {
				endpoints = []controlEndpoint{ep}
			}
		}
		if len(endpoints) > 0 {
			pending.Add(1)
			go func() { defer pending.Done(); p.offerCDN(callbackCtx, endpoints, maint != nil, handle) }()
		}
		for {
			raw, e := l.Accept()
			if e != nil {
				return
			}
			select {
			case slots <- struct{}{}:
			default:
				raw.Close()
				continue
			}
			pending.Add(1)
			go func() { defer func() { <-slots; pending.Done() }(); handle(raw) }()
		}
	}()
	for {
		var in incoming
		select {
		case err := <-liveDone:
			maint.current.stop()
			maint.current = nil
			return err
		case <-idle:
			active.close()
			if err := restore(); err != nil {
				return err
			}
			active = nil
			idle = nil
			testBase = 0
			staged = selection{}
			continue
		case item, ok := <-inputs:
			if !ok {
				return nil
			}
			in = item
		}
		wait := 14 * time.Second
		if in.cmd.Edge != 0 || len(in.cmd.Group) > 0 || in.cmd.Mode == "pause" {
			wait = 43 * time.Second
		}
		in.c.SetDeadline(time.Now().Add(wait))
		s := in.cmd
		if s.Mode == "port-edit" && maint == nil {
			json.NewEncoder(in.c).Encode(response{Error: "unpaired"})
			in.c.Close()
			continue
		}
		if ctx.Value(trialKey{}) == true && (len(s.Group) > 0 || s.Edge != 0 || len(s.Ports) != 0 || s.Mode != "pause" && !cloudMode(s.Mode) && !isKCP(s.Mode) && !isICMP(s.Mode) && s.Mode != "tcp") {
			json.NewEncoder(in.c).Encode(response{Error: "benchmark only"})
			in.c.Close()
			continue
		}
		s.Peer, _, _ = net.SplitHostPort(in.c.RemoteAddr().String())
		// Only a locally-created outbound callback, after token authentication,
		// represents the configured Iran endpoint through its CDN.
		s.CDNControlHost, s.CDNControlPort = "", 0
		if p.validControlEndpoint(in.cdn) {
			s.Peer = p.Iran
			s.CDNControlHost, s.CDNControlPort = in.cdn.Host, in.cdn.Port
		} else if maint != nil {
			s.CDNControlHost, s.CDNControlPort = maint.config.CDNControlHost, maint.config.CDNControlPort
		}
		if p.Iran != "" && s.Peer != p.Iran {
			json.NewEncoder(in.c).Encode(response{Error: "Iran source does not match pairing IPv4"})
			in.c.Close()
			continue
		}
		if a, ok := in.c.LocalAddr().(*net.TCPAddr); ok && a.Port == p.Base && (maint == nil || maint.config.CDNControlPort == 0) {
			stopOffer()
		}
		if p.cloud() && s.Mode != "pause" && (!allowedEdge(s.Mode, strconv.Itoa(p.Base)) || s.Reverse) {
			json.NewEncoder(in.c).Encode(response{Error: "invalid cloud selection"})
			in.c.Close()
			continue
		}
		if s.Mode == "icmp-ping" {
			note := icmpReport(s.Peer)
			json.NewEncoder(in.c).Encode(response{Note: note})
			in.c.Close()
			continue
		}
		data := p
		if s.Mode == "member-port" && maint == nil {
			json.NewEncoder(in.c).Encode(response{Error: "no active pairing"})
			in.c.Close()
			continue
		}
		if maint != nil {
			respond := func(a response) { json.NewEncoder(in.c).Encode(a); in.c.Close() }
			if s.Mode == "port-edit" {
				if active != nil || len(staged.Ports) > 0 {
					respond(response{Error: "finish route retest first"})
					continue
				}
				testBase = 0
				idle = nil
				if formatPorts(maint.config.Ports) == s.Session {
					respond(response{Note: s.Session})
					continue
				}
				if err := changeBackend(ctx, p, root, &maint.config, s); err != nil {
					respond(response{Error: err.Error()})
				} else {
					respond(response{Note: formatPorts(maint.config.Ports)})
				}
				continue
			}
			if !authorizedRenew(s, p.renew, maint.config.Ports) {
				respond(response{Error: "port mismatch"})
				continue
			}
			if s.Mode == "member-port" {
				if maint.current == nil {
					respond(response{Error: "origin switching"})
					continue
				}
				respond(memberPort(p, maint.config, s))
				continue
			}
			if maint.current == nil && s.Mode != "finalize" {
				active.close()
				active = nil
				staged = selection{}
				if err := restore(); err != nil {
					respond(response{Error: err.Error()})
					return err
				}
			}
			if s.Mode == "retest" {
				base, err := freshCompact()
				if err != nil {
					respond(response{Error: err.Error()})
					continue
				}
				active.close()
				active = nil
				staged = selection{}
				testBase = base
				idle = time.After(10 * time.Minute)
				respond(response{Note: "c" + strconv.Itoa(base)})
				continue
			}
			if s.Mode == "finalize" && testBase == 0 && s.DataBase != 0 && s.DataBase == maint.config.DataBase {
				respond(response{})
				continue
			}
			if testBase == 0 || s.DataBase != testBase {
				respond(response{Error: "retest expired"})
				continue
			}
			idle = time.After(10 * time.Minute)
			data.Base = testBase
			data.Compact = true
			if hasNative(maint.config) && hasNative(s) && (nativeKind(maint.config) != nativeKind(s) || maint.config.Peer != s.Peer) {
				respond(response{Error: "preserving active native interface"})
				continue
			}
			if s.Mode == "finalize" {
				if active != nil {
					select {
					case <-active.done:
						active.stop()
						active = nil
					default:
					}
				}
				if active == nil || len(staged.Ports) == 0 {
					if err := restore(); err != nil {
						respond(response{Error: err.Error()})
						return err
					}
					respond(response{Error: "no staged route"})
					continue
				}
				if err := persist(filepath.Join(root, "selected.json"), staged); err != nil {
					respond(response{Error: err.Error()})
					continue
				}
				prev := maint.current
				maint.current = active
				maint.config = staged
				liveDone = active.done
				active = nil
				staged = selection{}
				testBase = 0
				idle = nil
				respond(response{})
				prev.close()
				continue
			}
		} else {
			s.DataBase = 0
		}
		active.close()
		active = nil
		staged = selection{}
		var reply response
		s.Compact = data.Compact && data.Split
		if s.Mode != "pause" {
			if maint != nil && sharedOrigin(maint.config, s) {
				maint.current.close()
				maint.current = nil
				liveDone = nil
				idle = time.After(60 * time.Second)
			}
			for attempt := 0; attempt < 5; attempt++ {
				active, e = data.launch(ctx, s, root, host)
				var op *net.OpError
				if e == nil || !errors.As(e, &op) || op.Op != "listen" {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			if e != nil {
				if err := restore(); err != nil {
					json.NewEncoder(in.c).Encode(response{Error: errors.Join(e, err).Error()})
					in.c.Close()
					return err
				}
				reply.Error = e.Error()
			} else if len(s.Ports) > 0 {
				if maint != nil {
					staged = s
				} else if e = persist(filepath.Join(root, "selected.json"), s); e != nil {
					active.close()
					active = nil
					reply.Error = e.Error()
				}
			}
		}
		committed := maint == nil && reply.Error == "" && active != nil && len(s.Ports) > 0
		if committed && p.cloud() {
			ctx.Value(cfKey{}).(*edgeHub).bind(s.SNI)
		}
		json.NewEncoder(in.c).Encode(reply)
		in.c.Close()
		if committed {
			release()
			finish()
			l.Close()
			log.Printf("Paired: %s %v", s.Mode, s.Ports)
			run := active
			active = nil
			return maintain(ctx, p, root, host, run, s)
		}
	}
}
func localIP(s string) bool {
	ips, _ := net.InterfaceAddrs()
	for _, v := range ips {
		ip, _, _ := net.ParseCIDR(v.String())
		if ip.String() == s {
			return true
		}
	}
	return false
}
func localRoute() (string, error) {
	c, e := net.Dial("udp4", "192.0.2.1:9")
	if e != nil {
		return "", e
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).IP.String(), nil
}
func greRoute(ip, kind, name string) bool {
	r, e := exec.Command("ip", "-4", "route", "get", ip).Output()
	if e != nil {
		return false
	}
	parts := strings.Fields(string(r))
	for i, x := range parts {
		if x == "dev" && i+1 < len(parts) {
			b, e := exec.Command("ip", "-d", "-j", "link", "show", "dev", parts[i+1]).Output()
			var dev []struct {
				Info struct {
					Kind string `json:"info_kind"`
				} `json:"linkinfo"`
			}
			return e == nil && json.Unmarshal(b, &dev) == nil && len(dev) > 0 && dev[0].Info.Kind == kind && parts[i+1] == name
		}
	}
	return false
}

func sharedOrigin(old, next selection) bool {
	if len(next.Ports) == 0 {
		return false
	}
	edges := func(s selection) []selection {
		if len(s.Group) > 0 {
			return s.Group
		}
		return []selection{s}
	}
	for _, a := range edges(old) {
		if a.Reverse || a.Edge <= 0 || !cloudMode(a.Mode) {
			continue
		}
		for _, b := range edges(next) {
			if !b.Reverse && b.Edge == a.Edge && cloudMode(b.Mode) {
				return true
			}
		}
	}
	return false
}
