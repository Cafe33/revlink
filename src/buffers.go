package main

import (
	"io"
	"sync"
	"sync/atomic"
)

// Bound live large scratch buffers, independent of connection count.
var largeInUse atomic.Int64

const recordBytes = 16 << 10

var recordPool = sync.Pool{New: func() any { b := make([]byte, recordBytes); return &b }}

// Pack more busy TLS streams into the existing scratch budget.
func borrowPayload() *[]byte {
	limit := scratchLimit.Load()
	if !constrained.Load() && largeInUse.Load() < limit/2 {
		if largeInUse.Add(int64(copyBytes)) <= limit {
			return relayBuffers.Get().(*[]byte)
		}
		largeInUse.Add(-int64(copyBytes))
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

func acquireScratch() scratch { return scratch{p: smallBuffers.Get().(*[]byte)} }
func (s *scratch) put() {
	if len(*s.p) == copyBytes {
		relayBuffers.Put(s.p)
		largeInUse.Add(-int64(copyBytes))
	} else if len(*s.p) == recordBytes {
		recordPool.Put(s.p)
		largeInUse.Add(-recordBytes)
	} else {
		smallBuffers.Put(s.p)
	}
	s.p = nil
}
func (s *scratch) adjust(n int) {
	if len(*s.p) >= recordBytes {
		if n <= 2048 {
			s.cold++
		} else {
			s.cold = 0
		}
		if s.cold >= 3 || (constrained.Load() && len(*s.p) > recordBytes) {
			s.put()
			*s = acquireScratch()
		}
		return
	}
	if s.skip > 0 {
		s.skip--
		return
	}
	if n < 3072 {
		s.hot = 0
		return
	}
	if n == 4096 {
		s.hot = 2
	} else {
		s.hot++
	}
	if s.hot < 2 {
		return
	}
	s.hot = 0
	buf := borrowPayload()
	if buf == nil {
		s.skip = 8
		return
	}
	smallBuffers.Put(s.p)
	s.p = buf
}
func webCopy(dst io.Writer, src io.Reader) error {
	s := acquireScratch()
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
