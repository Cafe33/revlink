package main

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func BenchmarkEdgeReply(b *testing.B) {
	for _, batch := range []bool{false, true} {
		b.Run(map[bool]string{false: "old", true: "new"}[batch], func(b *testing.B) {
			const size = 1200
			count := b.N / 32
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				a, c := net.Pipe()
				defer c.Close()
				go func() {
					defer a.Close()
					p := make([]byte, size)
					for i := 0; i < count; i++ {
						if _, e := a.Write(p); e != nil {
							return
						}
					}
				}()
				var src io.Reader = c
				if batch {
					q := newEdgeBatch()
					defer q.Close()
					go func() { q.finish(webCopy(q, c)) }()
					src = q
				}
				s := acquireScratch()
				defer s.put()
				dst := rpcWriter{w}
				for {
					n, e := src.Read(*s.p)
					if n > 0 {
						if _, err := dst.Write((*s.p)[:n]); err != nil {
							return
						}
						w.(http.Flusher).Flush()
						s.adjust(n)
					}
					if e != nil {
						return
					}
				}
			}))
			srv.EnableHTTP2 = true
			srv.StartTLS()
			defer srv.Close()
			b.SetBytes(size)
			b.ResetTimer()
			var wg sync.WaitGroup
			for i := 0; i < 32; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					res, e := srv.Client().Get(srv.URL)
					if e != nil {
						b.Error(e)
						return
					}
					defer res.Body.Close()
					n, e := io.Copy(io.Discard, &rpcReader{r: res.Body})
					if e != nil || n != int64(count*size) || res.ProtoMajor != 2 {
						b.Error(n, e)
					}
				}()
			}
			wg.Wait()
		})
	}
}
