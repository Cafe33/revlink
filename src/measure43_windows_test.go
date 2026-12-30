package main

import (
	"io"
	"runtime"
	"sync"
	"testing"
	"time"
)

type held43 struct {
	wait chan int
	done chan bool
}

func (h held43) Write(p []byte) (int, error) { h.wait <- cap(p); <-h.done; return len(p), nil }
func TestMeasure43(t *testing.T) {
	h := held43{make(chan int), make(chan bool)}
	p := make([]byte, 16384)
	for i := 0; i < 32; i++ {
		go rpcWriter{h}.Write(p)
	}
	total := 0
	for i := 0; i < 32; i++ {
		total += <-h.wait
	}
	close(h.done)
	var a [1000]scratch
	quiet := 0
	for i := range a {
		s := acquireScratch()
		for j := 0; j < 8; j++ {
			s.adjust(100)
		}
		quiet += len(*s.p)
		a[i] = s
	}
	for i := range a {
		a[i].put()
	}
	runtime.GC()
	var wg sync.WaitGroup
	wg.Add(32)
	start := time.Now()
	cpu := loadCPU()
	for i := 0; i < 32; i++ {
		go func() {
			defer wg.Done()
			r, w := io.Pipe()
			done := make(chan int64)
			go func() { n, _ := io.Copy(io.Discard, &rpcReader{r: r}); done <- n }()
			for j := 0; j < 32768; j++ {
				if _, e := (rpcWriter{w}).Write(p); e != nil {
					t.Error(e)
					break
				}
			}
			w.Close()
			if <-done != 512<<20 {
				t.Error("short")
			}
		}()
	}
	wg.Wait()
	t.Logf("frame=%d quiet=%d GiB/s=%.2f cpu_s/GiB=%.4f", total, quiet, 16/time.Since(start).Seconds(), (loadCPU()-cpu)/16)
}
