package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"
)

var cfPlain = []int{80, 8080, 8880, 2052, 2082, 2086, 2095}

func cfPorts(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: revlink cf-ports your-proxied-domain")
	}
	h, e := domain(args[0])
	if e != nil || net.ParseIP(h) != nil {
		return errors.New("hostname only")
	}
	lookup, stop := context.WithTimeout(ctx, 5*time.Second)
	list, e := net.DefaultResolver.LookupNetIP(lookup, "ip4", h)
	stop()
	if e != nil {
		return e
	}
	var ips []string
	for _, a := range list {
		if edgeAddr(net.JoinHostPort(a.String(), "443")) {
			ips = append(ips, a.String())
		}
	}
	if len(ips) == 0 {
		return errors.New("no proxied Cloudflare IPv4 found for hostname")
	}
	return checkWebPorts(ctx, h, ips[0], nil)
}
func checkWebPorts(ctx context.Context, h, ip string, probe http.RoundTripper) error {
	fmt.Println("Domain DNS only / HEAD /pair / no token, redirects or tunnel changes")
	fmt.Println("PORT   SCHEME   HTTP   TOTAL ms   EDGE")
	ports := append(append([]int{}, edgePorts...), cfPlain...)
	for start := 0; start < len(ports); start += 4 {
		var wg sync.WaitGroup
		batch := ports[start:min(len(ports), start+4)]
		rows := make([]string, len(batch))
		for j, p := range batch {
			wg.Add(1)
			go func() {
				defer wg.Done()
				port := strconv.Itoa(p)
				scheme := "http"
				if allowedEdge("cf-ws", port) {
					scheme = "https"
				}
				dest := net.JoinHostPort(h, port)
				x, cancel := context.WithTimeout(ctx, 9*time.Second)
				defer cancel()
				req, err := http.NewRequestWithContext(x, "HEAD", scheme+"://"+dest+"/pair", nil)
				if err != nil {
					rows[j] = err.Error()
					return
				}
				tr := &http.Transport{DisableKeepAlives: true, ForceAttemptHTTP2: true, MaxResponseHeaderBytes: 32768,
					DialContext: func(c context.Context, n, a string) (net.Conn, error) {
						if a != dest {
							return nil, errors.New("unexpected destination")
						}
						d := net.Dialer{Timeout: 3 * time.Second}
						return d.DialContext(c, "tcp4", net.JoinHostPort(ip, port))
					}}
				defer tr.CloseIdleConnections()
				t := time.Now()
				var transport http.RoundTripper = tr
				if probe != nil {
					transport = probe
				}
				r, err := transport.RoundTrip(req)
				status := "ERR"
				info := ip
				if err != nil {
					info += " " + err.Error()
				} else {
					r.Body.Close()
					status = strconv.Itoa(r.StatusCode)
					info += rayID(r)
				}
				rows[j] = fmt.Sprintf("%-6s %-8s %-6s %8.1f   %s", port, scheme, status, float64(time.Since(t).Microseconds())/1000, info)
			}()
		}
		wg.Wait()
		for _, row := range rows {
			fmt.Println(row)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	fmt.Println("HTTP response only. Pairing and relay speed require an active origin on the chosen HTTPS port.")
	return nil
}
