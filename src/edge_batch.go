package main

import (
	"io"
	"sync"
)

// Single producer and consumer. Only combine bytes already available; never
// wait to fill. Start small and grow on backlog, capped to 16 KiB per stream.
const edgeMax = 16 << 10

type edgeBatch struct {
	mu            sync.Mutex
	ready         sync.Cond
	buf           *[]byte
	head, size    int
	closed        bool
	writerWaiting bool
	end           error
}

var edgeSmall = sync.Pool{New: func() any { b := make([]byte, 1024); return &b }}
var edgeMedium = sync.Pool{New: func() any { b := make([]byte, 4096); return &b }}
var edgeBlocks = sync.Pool{New: func() any { b := make([]byte, edgeMax); return &b }}

func edgeGet(n int) *[]byte {
	switch {
	case n <= 1024:
		return edgeSmall.Get().(*[]byte)
	case n <= 4096:
		return edgeMedium.Get().(*[]byte)
	default:
		return edgeBlocks.Get().(*[]byte)
	}
}
func edgePut(b *[]byte) {
	switch len(*b) {
	case 1024:
		edgeSmall.Put(b)
	case 4096:
		edgeMedium.Put(b)
	case edgeMax:
		edgeBlocks.Put(b)
	}
}

func newEdgeBatch() *edgeBatch { q := new(edgeBatch); q.ready.L = &q.mu; return q }
func (q *edgeBatch) release() {
	if q.buf != nil {
		edgePut(q.buf)
		q.buf = nil
	}
	q.head, q.size = 0, 0
}

func (q *edgeBatch) capacity() int {
	if q.buf == nil {
		return 0
	}
	return len(*q.buf)
}

// Must hold q.mu. Grow only when bytes are already queued or currently
// available to write. Do not copy or release live data while a reader owns it.
func (q *edgeBatch) grow(want int) {
	if want <= q.capacity() {
		return
	}
	b := edgeGet(min(want, edgeMax))
	if q.buf != nil {
		old := *q.buf
		n := copy((*b)[:q.size], old[q.head:min(len(old), q.head+q.size)])
		copy((*b)[n:q.size], old[:q.size-n])
		edgePut(q.buf)
	}
	q.buf = b
	q.head = 0
}

func (q *edgeBatch) Close() error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.closed = true
	q.release()
	q.ready.Broadcast()
	return nil
}
func (q *edgeBatch) finish(err error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if err == nil {
		err = io.EOF
	}
	q.end = err
	q.ready.Broadcast()
}
func (q *edgeBatch) Write(p []byte) (int, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	n := 0
	for n < len(p) {
		limit := edgeMax
		// During measured memory pressure, use a small queue for new streams.
		// Never shrink live data. Backpressure is applied instead of discarding it.
		if constrained.Load() {
			limit = max(4096, q.capacity())
		}
		for q.size == limit && !q.closed && q.end == nil {
			q.writerWaiting = true
			q.ready.Wait()
			q.writerWaiting = false
		}
		if q.closed || q.end != nil {
			return n, io.ErrClosedPipe
		}
		q.grow(q.size + min(limit-q.size, len(p)-n))
		buf := *q.buf
		tail := q.head + q.size
		if tail >= len(buf) {
			tail -= len(buf)
		}
		avail := min(len(p)-n, len(buf)-q.size)
		m := copy(buf[tail:], p[n:n+avail])
		m += copy(buf, p[n+m:n+avail])
		wasEmpty := q.size == 0
		q.size += m
		n += m
		if wasEmpty {
			q.ready.Signal()
		}
	}
	return n, nil
}
func (q *edgeBatch) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	for q.size == 0 && !q.closed && q.end == nil {
		q.ready.Wait()
	}
	if q.closed {
		return 0, io.ErrClosedPipe
	}
	if q.size == 0 {
		return 0, q.end
	}
	buf := *q.buf
	count := min(len(p), q.size)
	n := copy(p[:count], buf[q.head:min(len(buf), q.head+count)])
	n += copy(p[n:count], buf[:count-n])
	q.head += n
	if q.head >= len(buf) {
		q.head -= len(buf)
	}
	q.size -= n
	if q.size == 0 {
		q.release()
	}
	// Free ring-prefix space immediately, rather than waiting until all data drains.
	if q.writerWaiting {
		q.ready.Signal()
	}
	return n, nil
}
