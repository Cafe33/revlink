package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"golang.org/x/net/dns/dnsmessage"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type edgeChoice struct {
	IPs []string
	ECH []byte
}
type candidateKey struct{}

func edgeFile(m, h, p string) string { return filepath.Join(stateRoot, "edge-"+m+"-"+p+"-"+h+".json") }
func (d *linkDialer) edgeSettings(ctx context.Context) error {
	if choice, ok := ctx.Value(candidateKey{}).(edgeChoice); ok {
		d.pick = choice
		return nil
	}
	b, e := os.ReadFile(edgeFile(d.mode, d.edgeHost, d.edgePort))
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	if e = json.Unmarshal(b, &d.pick); e != nil {
		return e
	}
	if len(d.pick.IPs) == 0 || len(d.pick.IPs) > 16 {
		return errors.New("invalid edge profile")
	}
	for _, ip := range d.pick.IPs {
		if !edgeAddr(net.JoinHostPort(ip, d.edgePort)) {
			return errors.New("invalid edge address")
		}
	}
	d.preferred = d.pick.IPs
	d.pick.IPs = nil // Saved preferences may only reorder current DNS records.
	return nil
}
func (d *linkDialer) edgeTLS() *tls.Config {
	c := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: d.edgeHost, ClientSessionCache: edgeSessions, RootCAs: d.tcp.Config.RootCAs}
	if len(d.pick.ECH) > 0 {
		c.MinVersion = tls.VersionTLS13
		c.EncryptedClientHelloConfigList = d.pick.ECH
	}
	return c
}
func edgeECH(ctx context.Context, h string) ([]byte, error) {
	n, e := dnsmessage.NewName(h + ".")
	if e != nil {
		return nil, e
	}
	q := dnsmessage.Message{Header: dnsmessage.Header{RecursionDesired: true}, Questions: []dnsmessage.Question{{Name: n, Type: dnsmessage.TypeHTTPS, Class: dnsmessage.ClassINET}}}
	b, e := q.Pack()
	if e != nil {
		return nil, e
	}
	req, e := http.NewRequestWithContext(ctx, "POST", "https://cloudflare-dns.com/dns-query", bytes.NewReader(b))
	if e != nil {
		return nil, e
	}
	req.Header.Set("Accept", "application/dns-message")
	req.Header.Set("Content-Type", "application/dns-message")
	cl := http.Client{Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, e := cl.Do(req)
	if e != nil {
		return nil, e
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("DoH HTTP %d", res.StatusCode)
	}
	raw, e := io.ReadAll(io.LimitReader(res.Body, 65536))
	if e != nil {
		return nil, e
	}
	var msg dnsmessage.Message
	if e = msg.Unpack(raw); e != nil {
		return nil, e
	}
	return extractECH(msg, n)
}
func extractECH(m dnsmessage.Message, n dnsmessage.Name) ([]byte, error) {
	if !m.Response || m.Truncated || m.RCode != dnsmessage.RCodeSuccess || len(m.Questions) != 1 || m.Questions[0].Name != n || m.Questions[0].Type != dnsmessage.TypeHTTPS {
		return nil, errors.New("invalid HTTPS record response")
	}
	for _, a := range m.Answers {
		r, ok := a.Body.(*dnsmessage.HTTPSResource)
		if !ok || a.Header.Name != n || r.Priority == 0 || r.Target.String() != "." {
			continue
		}
		for _, param := range r.Params {
			if param.Key == dnsmessage.SVCParamECH && len(param.Value) > 0 {
				return param.Value, nil
			}
		}
	}
	return nil, errors.New("no compatible ECH config on tunnel hostname")
}

type edgeScore struct {
	ip             string
	good           int
	median, jitter float64
}

func orderEdges(a []edgeScore) {
	sort.SliceStable(a, func(i, j int) bool {
		x, y := a[i], a[j]
		if x.good != y.good {
			return x.good > y.good
		}
		return x.median+2*x.jitter < y.median+2*y.jitter
	})
}
func pickEdge(ctx context.Context, path directPath, ech, save, reset bool) error {
	host, port, e := net.SplitHostPort(path.peer)
	if e != nil {
		return e
	}
	h, e := domain(host)
	if e != nil || !allowedEdge(path.mode, port) {
		return errors.New("invalid Cloudflare route")
	}
	file := edgeFile(path.mode, h, port)
	if reset {
		if e = os.Remove(file); e != nil && !os.IsNotExist(e) {
			return e
		}
		fmt.Println("Profile cleared. Restart the affected service.")
		return nil
	}
	key, e := loadToken(filepath.Join(path.keys, "token"))
	if e != nil {
		return e
	}
	pin := readText(filepath.Join(path.keys, "pin.txt"))
	var choice edgeChoice
	if ech {
		choice.ECH, e = edgeECH(ctx, h)
		if e != nil {
			return e
		}
	}
	ips := edgeSources(ctx, h, port)
	fmt.Println("  Three authenticated tunnel checks per IP / RTT and jitter in ms")
	var rows []edgeScore
	for _, ip := range ips {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		choice.IPs = []string{ip}
		var rtts []float64
		var jitter float64
		var last error
		for attempt := range 3 {
			probe, stop := context.WithTimeout(context.WithValue(ctx, candidateKey{}, choice), 6*time.Second)
			r, err := measure(probe, path.mode, path.peer, h, pin, key, 0)
			stop()
			if err != nil {
				if deniedEdge(err) {
					return err
				}
				last = err
				if attempt > 0 && len(rtts) == 0 {
					break
				}
				continue
			}
			rtts = append(rtts, r.RTT)
			jitter += r.Jitter
		}
		if len(rtts) < 2 {
			fmt.Printf("  %-39s SKIP  %v\n", ip, last)
			continue
		}
		sort.Float64s(rtts)
		v := edgeScore{ip, len(rtts), rtts[len(rtts)/2], jitter / float64(len(rtts))}
		rows = append(rows, v)
		fmt.Printf("  %-39s %d/3 RTT %6.1f jitter %5.1f\n", ip, v.good, v.median, v.jitter)
	}
	if len(rows) == 0 {
		return errors.New("no verified route, existing settings unchanged")
	}
	orderEdges(rows)
	choice.IPs = nil
	for _, v := range rows[:min(3, len(rows))] {
		choice.IPs = append(choice.IPs, v.ip)
	}
	fmt.Println("  Best routes", strings.Join(choice.IPs, " > "), "ECH", ech)
	if save && ctx.Err() == nil {
		if e = persist(file, choice); e != nil {
			return e
		}
		fmt.Println("  Saved per host, port and protocol. Restart affected services to apply.")
	}
	return ctx.Err()
}
func edgePick(ctx context.Context, args []string) error {
	f := flag.NewFlagSet("edge-pick", flag.ContinueOnError)
	host := f.String("host", "", "standalone TLS hostname")
	compare := f.Bool("compare", false, "compare TLS with and without ECH")
	save := f.Bool("save", false, "save top addresses")
	ech := f.Bool("ech", false, "require ECH via Cloudflare DNS over HTTPS")
	reset := f.Bool("reset", false, "remove saved profile")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *host != "" || *compare {
		if *save || *reset || (*compare && *ech) {
			return errors.New("standalone comparison cannot save or reset routes, use --compare or --ech separately")
		}
		return independent(ctx, *host, *ech, *compare)
	}
	list, e := records()
	if e != nil {
		return e
	}
	var paths []directPath
	for _, r := range list {
		if !r.Entry || readPanelRow(r).state != "active" {
			continue
		}
		ps, err := directPaths(r, filepath.Join(stateRoot, r.Name))
		if err != nil {
			continue
		}
		for _, p := range ps {
			if cloudMode(p.mode) {
				paths = append(paths, p)
				fmt.Printf("  [%d] %s  %s  %s\n", len(paths), r.Name, label(p.mode), p.peer)
			}
		}
	}
	if len(paths) == 0 {
		return errors.New("no active Cloudflare route on Iran. For standalone TLS use bash test.sh --host YOUR_DOMAIN --compare")
	}
	fmt.Print("  Route number > ")
	var i int
	if _, e = fmt.Scanln(&i); e != nil || i < 1 || i > len(paths) {
		return errors.New("invalid route")
	}
	return pickEdge(ctx, paths[i-1], *ech, *save, *reset)
}
