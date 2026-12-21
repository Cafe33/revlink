package main

import (
	"io"
	"sync/atomic"
)

// Bound live large scratch buffers, independent of connection count.
var largeInUse atomic.Int64

type scratch struct {
	p         *[]byte
	hot, cold int
}

func acquireScratch() scratch { return scratch{p: smallBuffers.Get().(*[]byte)} }
func (s *scratch) put() {
	if len(*s.p) == copyBytes {
		relayBuffers.Put(s.p)
		largeInUse.Add(-int64(copyBytes))
	} else {
		smallBuffers.Put(s.p)
	}
	s.p = nil
}
func (s *scratch) adjust(n int) {
	if len(*s.p) == copyBytes {
		if n <= 2048 {
			s.cold++
		} else {
			s.cold = 0
		}
		if s.cold >= 3 || constrained.Load() {
			s.put()
			*s = acquireScratch()
		}
		return
	}
	if n < 3072 || constrained.Load() {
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
	if largeInUse.Add(int64(copyBytes)) > scratchLimit.Load() {
		largeInUse.Add(-int64(copyBytes))
		return
	}
	smallBuffers.Put(s.p)
	s.p = relayBuffers.Get().(*[]byte)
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
