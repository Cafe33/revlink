package main

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
)

type portProbe func(*http.Request) (*http.Response, error)

func (p portProbe) RoundTrip(r *http.Request) (*http.Response, error) { return p(r) }
func TestCFPortMatrix(t *testing.T) {
	var lock sync.Mutex
	seen := map[string]int{}
	err := checkWebPorts(context.Background(), "example.org", "104.16.0.1", portProbe(func(r *http.Request) (*http.Response, error) {
		lock.Lock()
		defer lock.Unlock()
		if r.Method != "HEAD" || r.URL.Hostname() != "example.org" || r.URL.Path != "/pair" || r.Body != nil || len(r.Header) != 0 {
			t.Error("unexpected diagnostic request")
		}
		seen[r.URL.Scheme+":"+r.URL.Port()]++
		return &http.Response{StatusCode: 403, Body: http.NoBody}, nil
	}))
	if err != nil || len(seen) != 13 {
		t.Fatal(err, seen)
	}
	for _, key := range strings.Fields("http:80 http:8080 http:8880 http:2052 http:2082 http:2086 http:2095 https:443 https:2053 https:2083 https:2087 https:2096 https:8443") {
		if seen[key] != 1 {
			t.Fatal(key)
		}
	}
}
