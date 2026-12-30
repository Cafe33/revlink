package main

import (
	"bytes"
	"fmt"
	"io"
	"testing"
	"testing/iotest"
)

func BenchmarkRPCPipe(b *testing.B) {
	for _, size := range []int{1200, 16384} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			b.SetParallelism(16)
			b.SetBytes(int64(size))
			b.ReportAllocs()
			b.RunParallel(func(pb *testing.PB) {
				r, w := io.Pipe()
				done := make(chan int64, 1)
				go func() {
					n, e := io.Copy(io.Discard, &rpcReader{r: r})
					if e != nil {
						b.Error(e)
					}
					r.Close()
					done <- n
				}()
				a := rpcWriter{w}
				p := make([]byte, size)
				var sent int64
				for pb.Next() {
					n, e := a.Write(p)
					if e != nil {
						b.Error(e)
						break
					}
					sent += int64(n)
				}
				w.Close()
				if <-done != sent {
					b.Error("lost payload")
				}
			})
		})
	}
}
func TestRPCFragments42(t *testing.T) {
	var wire, want bytes.Buffer
	for _, n := range []int{1, 127, 128, 1200, 16383, 16384, 65536, 65537} {
		p := bytes.Repeat([]byte{byte(n)}, n)
		want.Write(p)
		if _, e := (rpcWriter{&wire}).Write(p); e != nil {
			t.Fatal(e)
		}
	}
	for _, r := range []io.Reader{bytes.NewReader(wire.Bytes()), iotest.OneByteReader(bytes.NewReader(wire.Bytes()))} {
		got, e := io.ReadAll(&rpcReader{r: r})
		if e != nil || !bytes.Equal(got, want.Bytes()) {
			t.Fatal("payload", e)
		}
	}
}
