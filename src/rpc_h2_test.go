package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func BenchmarkRPCOverH2(b *testing.B) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 2 {
			b.Error("HTTP2 required")
		}
		n, e := io.Copy(io.Discard, &rpcReader{r: r.Body})
		if e != nil {
			b.Error(e)
		}
		fmt.Fprint(w, n)
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	client := srv.Client()
	const size = 1200
	b.SetBytes(size)
	b.ReportAllocs()
	var wg sync.WaitGroup
	for j := 0; j < 32; j++ {
		wg.Add(1)
		go func(j int) {
			defer wg.Done()
			q := newEdgeBatch()
			r, w := q, q
			defer r.Close()
			count := (b.N + 31 - j) / 32
			go func() {
				defer w.finish(nil)
				a := rpcWriter{w}
				p := make([]byte, size)
				for i := 0; i < count; i++ {
					if _, e := a.Write(p); e != nil {
						return
					}
				}
			}()
			res, e := client.Post(srv.URL+rpcPath, "application/grpc+proto", r)
			if e != nil {
				b.Error(e)
				return
			}
			defer res.Body.Close()
			got, e := io.ReadAll(res.Body)
			if e != nil || string(got) != fmt.Sprint(count*size) {
				b.Error("short response", e)
			}
		}(j)
	}
	wg.Wait()
}
