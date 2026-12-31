package main

import (
	"io"
	"os"
	"sync"
	"sync/atomic"
)

// Bound live large scratch buffers, independent of connection count.
var smallVM bool
var quiet460 = os.Getenv("REVLINK_QUIET_SHRINK") == "1"
var largeInUse atomic.Int64

const recordBytes = 16 << 10

const denseBytes = 32 << 10
const denseThreshold = 48

var densePool = sync.Pool{New: func() any { b := make([]byte, denseBytes); return &b }}
var recordPool = sync.Pool{New: func() any { b := make([]byte, recordBytes); return &b }}

// Pack more busy TLS streams into the existing scratch budget.
func borrowPayload() *[]byte {
	return borrowSized(smallVM || inFlight.Load() >= denseThreshold, false)
}
func borrowSized(compact, tlsRead bool) *[]byte {
	limit := scratchLimit.Load()
	if !tlsRead && !constrained.Load() && largeInUse.Load() < limit/2 {
		if compact && copyBytes > denseBytes {
			if largeInUse.Add(denseBytes) <= limit {
				return densePool.Get().(*[]byte)
			}
			largeInUse.Add(-denseBytes)
		} else {
			if largeInUse.Add(int64(copyBytes)) <= limit {
				return relayBuffers.Get().(*[]byte)
			}
			largeInUse.Add(-int64(copyBytes))
		}
	}
	if largeInUse.Add(recordBytes) <= limit {
		return recordPool.Get().(*[]byte)
	}
	largeInUse.Add(-recordBytes)
	return nil
}

type scratch struct {
	p         *[]byte
	hot, cold int
	skip      int
}

var idlePool = sync.Pool{New: func() any { b := make([]byte, 1024); return &b }}

func idleScratch() scratch    { return scratch{p: idlePool.Get().(*[]byte)} }
func acquireScratch() scratch { return scratch{p: smallBuffers.Get().(*[]byte)} }
func (s *scratch) put() {
	if len(*s.p) == 1024 {
		idlePool.Put(s.p)
	} else if len(*s.p) == copyBytes {
		relayBuffers.Put(s.p)
		largeInUse.Add(-int64(copyBytes))
	} else if len(*s.p) == denseBytes {
		densePool.Put(s.p)
		largeInUse.Add(-denseBytes)
	} else if len(*s.p) == recordBytes {
		recordPool.Put(s.p)
		largeInUse.Add(-recordBytes)
	} else {
		smallBuffers.Put(s.p)
	}
	s.p = nil
}
func (s *scratch) adjust(n int) { s.adjustRead(n, false) }

// A TLS Read returns at most one plaintext record. A larger buffer here
// pins memory without coalescing any additional records.
func (s *scratch) adjustRead(n int, tlsRead bool) {
	if len(*s.p) == 1024 {
		if n == 1024 {
			// Skip one resize and one split read on the first full TLS record.
			if smallVM && tlsRead {
				if b := borrowSized(true, true); b != nil {
					s.put()
					*s = scratch{p: b}
					return
				}
			}
			s.put()
			*s = acquireScratch()
		}
		return
	}
	if len(*s.p) >= recordBytes {
		if n < 2048 {
			s.cold++
		} else {
			s.cold = 0
		}
		if s.cold >= 12 || (s.cold >= 3 && (n < 1024 || constrained.Load())) {
			s.put()
			*s = acquireScratch()
		} else if (len(*s.p) > recordBytes && constrained.Load()) || (len(*s.p) > denseBytes && (smallVM || inFlight.Load() >= denseThreshold)) {
			// Keep a busy stream at record size or above if budget permits.
			s.put()
			*s = scratch{p: borrowSized(true, tlsRead)}
			if s.p == nil {
				*s = acquireScratch()
			}
		}
		return
	}
	// Return quiet streams to the initial pool without shrinking on a short burst.
	if quiet460 && n < 512 {
		s.cold++
		if s.cold >= 8 {
			s.put()
			*s = idleScratch()
			return
		}
	} else {
		s.cold = 0
	}
	if s.skip > 0 {
		s.skip--
		return
	}
	if n < 2048 {
		s.hot = 0
		return
	}
	if n == 4096 {
		s.hot = 4
	} else {
		s.hot++
		if n >= 3072 {
			s.hot++
		}
	}
	if s.hot < 4 {
		return
	}
	s.hot = 0
	// Blocking reads may hold this buffer throughout a long idle period.
	buf := borrowSized(smallVM || inFlight.Load() >= denseThreshold, tlsRead)
	if buf == nil {
		s.skip = 8
		return
	}
	smallBuffers.Put(s.p)
	s.p = buf
}
func webCopy(dst io.Writer, src io.Reader) error {
	s := idleScratch()
	defer s.put()
	for {
		n, e := src.Read(*s.p)
		if n > 0 {
			w, err := dst.Write((*s.p)[:n])
			if err != nil {
				return err
			}
			if w != n {
				return io.ErrShortWrite
			}
			s.adjust(n)
		}
		if e == io.EOF {
			return nil
		}
		if e != nil {
			return e
		}
	}
}
