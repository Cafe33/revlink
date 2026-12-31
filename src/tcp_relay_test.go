package main

import (
	"io"
	"net"
	"sync/atomic"
	"testing"

	utls "github.com/refraction-networking/utls"
)

func TestTCPRecordBudget(t *testing.T) {
	if isChromeTCP(&net.TCPConn{}) || !isChromeTCP(&utls.UConn{}) {
		t.Fatal("misclassified TLS reader")
	}
	old := scratchLimit.Load()
	before := largeInUse.Load()
	scratchLimit.Store(before + 1<<20)
	defer scratchLimit.Store(old)
	b := borrowSized(false, isChromeTCP(&utls.UConn{}))
	if b == nil {
		t.Fatal("no buffer")
	}
	s := scratch{p: b}
	if len(*b) != recordBytes {
		t.Errorf("got %d byte TLS buffer", len(*b))
	}
	s.put()
	if largeInUse.Load() != before {
		t.Fatal("scratch accounting leak")
	}
}

func TestTCPBurstAccounting(t *testing.T) {
	inFlight.Add(8)
	defer inFlight.Add(-8)
	for _, tcp := range []bool{false, true} {
		var total atomic.Uint64
		w := trackedWriter{dst: io.Discard, tcp: tcp, total: &total}
		buf := make([]byte, 16<<10)
		for i := 0; i < 4; i++ {
			if n, e := w.Write(buf); n != len(buf) || e != nil {
				t.Fatalf("write %d: %d, %v", i, n, e)
			}
		}
		if (w.pending == 0) != tcp || total.Load() != 64<<10 {
			t.Errorf("tcp=%t pending=%d total=%d", tcp, w.pending, total.Load())
		}
		w.flush()
	}
}
