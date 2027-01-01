package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestExperiment2EdgeTierAndRing(t *testing.T) {
	q := newEdgeBatch()
	defer q.Close()
	a := bytes.Repeat([]byte{1}, 800)
	if _, e := q.Write(a); e != nil || q.capacity() != 1024 {
		t.Fatal(e, q.capacity())
	}
	got := make([]byte, 600)
	if n, e := q.Read(got); e != nil || n != 600 || !bytes.Equal(got, a[:600]) {
		t.Fatal(n, e)
	}
	b := bytes.Repeat([]byte{2}, 750)
	if _, e := q.Write(b); e != nil || q.capacity() != 1024 {
		t.Fatal(e, q.capacity())
	}
	c := bytes.Repeat([]byte{3}, 3000)
	if _, e := q.Write(c); e != nil || q.capacity() != 4096 {
		t.Fatal(e, q.capacity())
	}
	q.finish(nil)
	all, e := io.ReadAll(q)
	want := append(append(append([]byte{}, a[600:]...), b...), c...)
	if e != nil || !bytes.Equal(all, want) || q.capacity() != 0 {
		t.Fatal(len(all), e, q.capacity())
	}
}
func TestExperiment2PressureBackpressure(t *testing.T) {
	old := constrained.Swap(true)
	defer constrained.Store(old)
	q := newEdgeBatch()
	defer q.Close()
	payload := bytes.Repeat([]byte{42}, 8192)
	done := make(chan error, 1)
	go func() { _, e := q.Write(payload); q.finish(e); done <- e }()
	// Writer must be blocked by bounded queue, not discard data.
	select {
	case e := <-done:
		t.Fatal("write should block", e)
	case <-time.After(5 * time.Millisecond):
	}
	q.mu.Lock()
	c := q.capacity()
	q.mu.Unlock()
	if c > 4096 {
		t.Fatal(c)
	}
	all, e := io.ReadAll(q)
	if e != nil || !bytes.Equal(all, payload) {
		t.Fatal(len(all), e)
	}
	if e = <-done; e != nil {
		t.Fatal(e)
	}
}
func TestExperiment2DynamicGC(t *testing.T) {
	for _, tc := range []struct {
		active, used, limit int64
		pressure            bool
		want                int
	}{
		{0, 20, 100, false, 50}, {16, 49, 100, false, 75}, {16, 50, 100, false, 50}, {60, 20, 100, true, 50}, {16, 20, 0, false, 50},
	} {
		if n := gcTarget(50, tc.active, tc.used, tc.limit, tc.pressure); n != tc.want {
			t.Fatal(tc, n)
		}
	}
}
func TestExperiment2CgroupLimits(t *testing.T) {
	r := t.TempDir()
	write := func(p, s string) {
		p = filepath.Join(r, p)
		if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(p, []byte(s), 0600); e != nil {
			t.Fatal(e)
		}
	}
	write("memory.max", "max")
	write("system.slice/memory.max", "536870912")
	write("system.slice/revlink.service/memory.max", "1073741824")
	if n := cgroupMemoryLimit(r, "0::/system.slice/revlink.service"); n != 536870912 {
		t.Fatal(n)
	}
	write("memory/memory.limit_in_bytes", "9223372036854771712")
	write("memory/revlink/memory.limit_in_bytes", "134217728")
	if n := cgroupMemoryLimit(r, "5:memory:/revlink"); n != 134217728 {
		t.Fatal(n)
	}
}
func TestExperiment2TimerReuse(t *testing.T) {
	for range 20 {
		slots := make(chan struct{}, 1)
		if !bulkTurn(slots) {
			t.Fatal("initial")
		}
		if bulkTurn(slots) {
			t.Fatal("overflow")
		}
		<-slots
		if !bulkTurn(slots) {
			t.Fatal("stale timer")
		}
	}
}
