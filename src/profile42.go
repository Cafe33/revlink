package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"time"

	utls "github.com/refraction-networking/utls"
)

func linkProof(c net.Conn, mode string, key []byte) []byte {
	if mode != "bound" {
		return key
	}
	var binding []byte
	var e error
	switch t := c.(type) {
	case interface{ ConnectionState() tls.ConnectionState }:
		st := t.ConnectionState()
		binding, e = st.ExportKeyingMaterial("EXPORTER-RevLink42", nil, 32)
	case interface{ ConnectionState() utls.ConnectionState }:
		st := t.ConnectionState()
		binding, e = st.ExportKeyingMaterial("EXPORTER-RevLink42", nil, 32)
	default:
		return nil
	}
	if e != nil {
		return nil
	}
	mac := hmac.New(sha256.New, key)
	mac.Write(binding)
	return mac.Sum(nil)
}
func clientTLS(pin, name string) tls.Dialer {
	return tls.Dialer{NetDialer: &net.Dialer{Timeout: 4 * time.Second}, Config: &tls.Config{
		MinVersion: tls.VersionTLS13, ServerName: name, InsecureSkipVerify: true,
		VerifyConnection: func(s tls.ConnectionState) error {
			if len(s.PeerCertificates) < 1 {
				return errors.New("certificate missing")
			}
			x := s.PeerCertificates[0]
			sum := sha256.Sum256(x.Raw)
			want, e := hex.DecodeString(pin)
			if e != nil || subtle.ConstantTimeCompare(want, sum[:]) != 1 || time.Now().Before(x.NotBefore) || time.Now().After(x.NotAfter) {
				return errors.New("certificate pin or date invalid")
			}
			return nil
		}}}
}

type sample struct {
	cdn2          bool
	Reverse       bool
	Mode, Path    string
	RTT, Down, Up float64
	Jitter        float64
	Name          string
	Edge          int
	Picks         []sample
	trace         rateTrace
	parallel      *capacityReport
}

func (s sample) score() float64 {
	if s.Down <= 0 || s.Up <= 0 {
		return 0
	}
	return 2 / (1/s.Down + 1/s.Up) / (1 + (s.RTT+2*s.Jitter)/150)
}
func label(m string) string {
	if m == "cdn2-ws" {
		return "CDN2 WSS"
	}
	if m == "cdn2-grpc" {
		return "CDN2 gRPC"
	}
	if m == "ssh22" {
		return "SSH :22"
	}
	if m == "ssh32" {
		return "SSH Auto"
	}
	switch m {
	case "game":
		return "Game KCP"
	case "cf-ws":
		return "CDN WSS"
	case "cf-grpc":
		return "CDN gRPC"
	case "balance":
		return "Balancer"
	case "tcp":
		return "TCP/TLS"
	case "https":
		return "HTTPS/H2"
	case "bound":
		return "TLS-Bound"
	case "reality":
		return "REALITY"
	case "grpc":
		return "gRPC/TLS"
	case "ipip":
		return "IPIP + TLS"
	case "gre":
		return "GRE + TLS"
	case "udp-hop":
		return "UDP Hop KCP"
	case "icmp":
		return "ICMP + TLS"
	}
	return m
}

const liteTick byte = 45

func batchBytes(t byte) int {
	if t == liteTick {
		return 4096
	}
	return 65536
}
func batchLimit(ticks byte) int {
	if ticks == 71 {
		return 128
	}
	if ticks == 72 {
		return 512
	}
	if ticks == liteTick {
		return 32
	}
	if ticks == 60 {
		return 16384
	}
	return 2048
}
func sendBatch(c net.Conn, ticks byte) error {
	d := time.Duration(ticks) * 100 * time.Millisecond
	if ticks == 71 {
		d = 800 * time.Millisecond
	}
	if ticks == 72 {
		d = 2 * time.Second
	}
	block := probeBlock[:batchBytes(ticks)+1]

	end := time.Now().Add(d)
	for n := 0; n < batchLimit(ticks) && time.Now().Before(end); n++ {
		if ticks == liteTick {
			time.Sleep(16 * time.Millisecond)
		}
		if k, e := c.Write(block); e != nil {
			return e
		} else if k != len(block) {
			return io.ErrShortWrite
		}
	}
	return putByte(c, 0)
}
func receiveBatch(c net.Conn, ticks byte, tr *rateTrace) (float64, error) {
	slab := probePool.Get().(*[65537]byte)
	defer probePool.Put(slab)
	size := batchBytes(ticks)
	t := time.Now()
	if _, err := io.ReadFull(c, slab[:1]); err != nil {
		return 0, err
	}
	marker := slab[0]
	n := 0
	// Consume the next marker with the current payload. Never read beyond
	// the terminal marker into the upload handshake.
	for marker == 1 {
		if n == batchLimit(ticks) {
			return 0, errors.New("probe limit")
		}
		if _, err := io.ReadFull(c, slab[:size+1]); err != nil {
			return 0, err
		}
		marker = slab[size]
		n++
		if tr != nil {
			tr.observe(time.Since(t), size)
		}
	}
	if n == 0 || marker != 0 {
		return 0, errors.New("bad probe frame")
	}
	elapsed := time.Since(t)
	total := int64(n) * int64(size)
	if tr != nil {
		tr.elapsed = elapsed
		tr.total = total
	}
	return float64(total) * 8e-6 / elapsed.Seconds(), nil
}
func serveSample(c net.Conn, m string) {
	select {
	case speedSlots <- struct{}{}:
		defer func() { <-speedSlots }()
	default:
		return
	}
	serveSampleBody(c, m)
}
func serveSampleBody(c net.Conn, m string) {
	c.SetDeadline(time.Now().Add(22 * time.Second))
	if putByte(c, 0) != nil {
		return
	}
	for i := 0; i < 3; i++ {
		v, e := readByte(c)
		if e != nil || putByte(c, v) != nil {
			return
		}
	}
	ms, e := readByte(c)
	if e != nil || ms < 1 || ms > 30 && ms != 60 && ms != liteTick && ms != 71 && ms != 72 {
		return
	}
	if sendBatch(c, ms) != nil {
		return
	}
	if v, e := readByte(c); e != nil || v != 9 || putByte(c, 9) != nil {
		return
	}
	rate, e := receiveBatch(c, ms, nil)
	if e == nil {
		binary.Write(c, binary.BigEndian, rate)
	}
}
func measure(ctx context.Context, m, addr, name, pin string, key []byte, ticks byte) (sample, error) {
	ctx, cancel := context.WithTimeout(ctx, 26*time.Second)
	defer cancel()
	r := sample{Mode: m, Path: label(m)}
	d, e := newLinkDialer(ctx, m, addr, clientTLS(pin, name), key)
	if e != nil {
		return r, e
	}
	if ticks == 71 || ticks == 72 || ticks == screenTick {
		return parallelCapacity(r, ticks, func() (net.Conn, error) {
			c, e := dialSetup(ctx, d, addr)
			if e != nil {
				return nil, e
			}
			context.AfterFunc(ctx, func() { c.Close() })
			c.SetDeadline(time.Now().Add(20 * time.Second))
			if _, e = c.Write(append(append([]byte{}, linkProof(c, m, key)...), 84)); e != nil {
				c.Close()
				return nil, e
			}
			return c, nil
		})
	}
	c, e := dialSetup(ctx, d, addr)
	if e != nil {
		return r, fmt.Errorf("connect %s: %w", addr, e)
	}
	defer c.Close()
	defer context.AfterFunc(ctx, func() { c.Close() })()
	c.SetDeadline(time.Now().Add(21 * time.Second))
	if _, e = c.Write(append(append([]byte{}, linkProof(c, m, key)...), 84)); e != nil {
		return r, e
	}
	return exchange(c, r, ticks)
}
func exchange(c net.Conn, r sample, ticks byte) (sample, error) {
	_, e := readByte(c)
	if e != nil {
		return r, e
	}
	a := []float64{}
	for i := byte(1); i <= 3; i++ {
		t := time.Now()
		if e = putByte(c, i); e != nil {
			return r, e
		}
		v, e := readByte(c)
		if e != nil || v != i {
			return r, fmt.Errorf("echo failed: %v", e)
		}
		a = append(a, float64(time.Since(t).Microseconds())/1000)
	}
	for i := 1; i < len(a); i++ {
		r.Jitter += max(a[i]-a[i-1], a[i-1]-a[i])
	}
	r.Jitter /= float64(len(a) - 1)
	sort.Float64s(a)
	r.RTT = a[1]
	if ticks == 0 {
		return r, nil
	}
	if e = putByte(c, ticks); e != nil {
		return r, e
	}
	r.Down, e = receiveBatch(c, ticks, &r.trace)
	if e != nil {
		return r, fmt.Errorf("download: %w", e)
	}
	if e = putByte(c, 9); e != nil {
		return r, e
	}
	if v, e := readByte(c); e != nil || v != 9 {
		return r, errors.New("upload not ready")
	}
	if e = sendBatch(c, ticks); e != nil {
		return r, fmt.Errorf("upload: %w", e)
	}
	e = binary.Read(c, binary.BigEndian, &r.Up)
	return r, e
}
