package main

import (
	"io"
	"sync"
)

// Single producer and consumer. Only combine bytes already available, never wait to fill.
type edgeBatch struct {
	mu     sync.Mutex
	ready  sync.Cond
	buf    *[16384]byte
	lo, hi int
	closed bool
	end    error
}

var edgeBlocks = sync.Pool{New: func() any { return new([16384]byte) }}

func newEdgeBatch() *edgeBatch { q := new(edgeBatch); q.ready.L = &q.mu; return q }
func (q *edgeBatch) release() {
	if q.buf != nil {
		edgeBlocks.Put(q.buf)
		q.buf = nil
	}
	q.lo, q.hi = 0, 0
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
		for q.hi == 16384 && !q.closed && q.end == nil {
			q.ready.Wait()
		}
		if q.closed || q.end != nil {
			return n, io.ErrClosedPipe
		}
		if q.buf == nil {
			q.buf = edgeBlocks.Get().(*[16384]byte)
		}
		m := copy(q.buf[q.hi:], p[n:])
		q.hi += m
		n += m
		q.ready.Signal()
	}
	return n, nil
}
func (q *edgeBatch) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	for q.hi == 0 && !q.closed && q.end == nil {
		q.ready.Wait()
	}
	if q.closed {
		return 0, io.ErrClosedPipe
	}
	if q.hi == 0 {
		return 0, q.end
	}
	n := copy(p, q.buf[q.lo:q.hi])
	q.lo += n
	if q.lo == q.hi {
		q.release()
		q.ready.Signal()
	}
	return n, nil
}
