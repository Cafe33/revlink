package main

import (
	"bytes"
	"io"
	"net"
	"testing"
)

func TestFinalParallelSample(t *testing.T) {
	rows, _ := rankedTwice([]probe{{"tcp", false}}, func(_ probe, prev *sample) (sample, error) {
		r := sample{Mode: "tcp", Down: 100, Up: 200, RTT: 10, parallel: &capacityReport{streams: 16}}
		if prev != nil {
			r.Down = 56
			r.Up = 76
			r.parallel.streams = 32
		}
		return r, nil
	}, func(int, int, string) {})
	if len(rows) != 1 || rows[0].Down != 56 || rows[0].Up != 76 || rows[0].parallel.streams != 32 {
		t.Fatal(rows)
	}
}

type batchTestConn struct {
	net.Conn
	r *bytes.Reader
}

func (b batchTestConn) Read(x []byte) (int, error)  { return b.r.Read(x) }
func (b batchTestConn) Write(x []byte) (int, error) { return len(x) - 1, nil }
func TestBatchBoundary(t *testing.T) {
	if e := sendBatch(batchTestConn{}, 71); e != io.ErrShortWrite {
		t.Fatal(e)
	}
	for _, tick := range []byte{71, 72, liteTick} {
		p := append([]byte{1}, make([]byte, batchBytes(tick))...)
		for _, bad := range [][]byte{nil, {0}, {2}, p, append(p, 2)} {
			if _, e := receiveBatch(batchTestConn{r: bytes.NewReader(bad)}, tick, nil); e == nil {
				t.Fatal("invalid frame accepted")
			}
		}
		b := batchTestConn{r: bytes.NewReader(append(append(append([]byte{}, p...), p...), 0, 9))}
		var tr rateTrace
		if _, e := receiveBatch(b, tick, &tr); e != nil || tr.total != int64(2*batchBytes(tick)) || b.r.Len() != 1 {
			t.Fatal(e, tr.total, b.r.Len())
		}
	}
}

func TestStreamPlan(t *testing.T) {
	for _, c := range []struct {
		profile string
		streams int
		wire    byte
	}{
		{"screen", 16, 71}, {"16quick", 32, 71}, {"16full", 32, 72},
	} {
		n, wire := streamPlan((pair{profile: c.profile}).ticks(20))
		if n != c.streams || wire != c.wire {
			t.Fatalf("%s: got %d streams, tick %d", c.profile, n, wire)
		}
	}
	t.Setenv("REVLINK_TEST", "")
	m := new(menuReader)
	for _, want := range []string{"Auto", "Quick", "Full", "Auto"} {
		if got := m.testProfile(); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
		m.toggleProfile()
	}
}
