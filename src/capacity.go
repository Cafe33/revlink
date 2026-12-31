package main

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"net"
	"sort"
	"sync"
	"time"
)

var probeBlock = [65537]byte{1}
var probePool = sync.Pool{New: func() any { return new([65537]byte) }}

type capacityReport struct {
	streams        int
	loaded, dl, ul float64
	down, up       time.Duration
}
type countConn struct {
	net.Conn
	payload int64
}

func (c *countConn) Write(p []byte) (int, error) {
	n, e := c.Conn.Write(p)
	if e == nil && n > 1 {
		c.payload += int64(n - 1)
	}
	return n, e
}
func (v *capacityReport) loadText() string {
	if v.loaded < 0 {
		return "RTT n/a"
	}
	return fmt.Sprintf("load %.1fms", v.loaded)
}
func loadedSamples(ctx context.Context, sock string) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			r, e := socketMeasure(sock, "live", 0)
			if ctx.Err() != nil {
				return
			}
			if e == nil {
				fmt.Printf("  Loaded RTT %.1f ms\n", r.RTT)
			}
		}
	}
}

func streamPlan(ticks byte) (int, byte) {
	if ticks == screenTick {
		return 16, 71
	}
	return 32, ticks
}

// All streams enter each phase together. Include the receiver acknowledgement
// in upload time. A partial batch is never extrapolated to the requested stream count.
func parallelCapacity(r sample, ticks byte, open func() (net.Conn, error)) (sample, error) {
	n, ticks := streamPlan(ticks)
	cs := make([]countConn, n)
	rows := make([]sample, n)
	traces := make([]rateTrace, n)
	defer func() {
		for i := range cs {
			if cs[i].Conn != nil {
				cs[i].Close()
			}
		}
	}()
	phase := func(fn func(int) error) error {
		done := make(chan error, len(cs))
		for i := range cs {
			go func() { done <- fn(i) }()
		}
		var first error
		bad := 0
		for range cs {
			if e := <-done; e != nil {
				bad++
				if first == nil {
					first = e
				}
			}
		}
		if bad > 0 {
			return fmt.Errorf("%d/%d streams failed: %w", bad, n, first)
		}
		return nil
	}
	err := phase(func(i int) error {
		c, e := open()
		if e != nil {
			return e
		}
		cs[i].Conn = c
		rows[i], e = exchange(c, r, 0)
		return e
	})
	if err != nil {
		return r, err
	}
	var a []float64
	for _, v := range rows {
		a = append(a, v.RTT)
		r.Jitter += v.Jitter / float64(n)
	}
	sort.Float64s(a)
	r.RTT = (a[n/2-1] + a[n/2]) / 2
	info := &capacityReport{loaded: -1, streams: n}
	probe := make(chan float64, 1)
	go func(r sample) {
		time.Sleep(5 * time.Millisecond)
		c, e := open()
		if e != nil {
			probe <- -1
			return
		}
		defer c.Close()
		v, e := exchange(c, r, 0)
		if e != nil {
			probe <- -1
			return
		}
		probe <- v.RTT
	}(r)
	start := time.Now()
	err = phase(func(i int) error {
		c := cs[i].Conn
		if e := putByte(c, ticks); e != nil {
			return e
		}
		_, e := receiveBatch(c, ticks, &traces[i])
		return e
	})
	info.down = time.Since(start)
	if err == nil {
		err = phase(func(i int) error {
			c := cs[i].Conn
			if e := putByte(c, 9); e != nil {
				return e
			}
			b, e := readByte(c)
			if e != nil || b != 9 {
				return fmt.Errorf("upload sync %v", e)
			}
			return nil
		})
	}
	if err == nil {
		start = time.Now()
		err = phase(func(i int) error {
			c := &cs[i]
			if e := sendBatch(c, ticks); e != nil {
				return e
			}
			var ack float64
			if err := binary.Read(c, binary.BigEndian, &ack); err != nil {
				return err
			}
			if ack <= 0 || math.IsNaN(ack) || math.IsInf(ack, 0) {
				return fmt.Errorf("invalid upload receipt")
			}
			return nil
		})
		info.up = time.Since(start)
	}
	info.loaded = <-probe
	if err != nil {
		return r, err
	}
	var down, up int64
	for i := range cs {
		down += traces[i].total
		up += cs[i].payload
	}
	r.Down = float64(down) * 8e-6 / info.down.Seconds()
	r.Up = float64(up) * 8e-6 / info.up.Seconds()
	info.dl = r.Down
	info.ul = r.Up
	r.parallel = info
	return r, nil
}
