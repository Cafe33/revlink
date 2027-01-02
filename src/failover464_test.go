package main

import (
	"context"
	"errors"
	"io"
	"net"
	"reflect"
	"sync/atomic"
	"testing"
	"time"
)

func TestThreeRoutesThirdSurvives(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var lanes []*lane
	var count atomic.Int32
	for i := 0; i < 3; i++ {
		q := newQueue()
		defer q.Close()
		l := &lane{queues: map[int]*edgeQueue{6001: q, 0: newQueue()}, label: "test"}
		lanes = append(lanes, l)
		if i < 2 {
			q.Close()
			continue
		}
		go func() {
			c, e := q.Accept()
			if e == nil {
				count.Add(1)
				claim(c)
				c.Close()
			}
		}()
	}
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	if !routeOne(ctx, a, 6001, lanes) || count.Load() != 1 || lanes[0].failed.Load() != 1 || lanes[1].failed.Load() != 1 {
		t.Fatal("third route did not serve", count.Load(), lanes[0].failed.Load(), lanes[1].failed.Load())
	}
}
func TestIndependentGroupSupervisorRecovers(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := make(chan error, 1)
	done := make(chan struct{})
	var calls atomic.Int32
	go func() {
		defer close(done)
		superviseGroupMember(ctx, 0, first, func() (*live, error) {
			if calls.Add(1) < 3 {
				return nil, errors.New("unavailable")
			}
			c, stop := context.WithCancel(ctx)
			l := &live{stop, make(chan error, 1)}
			go func() { <-c.Done(); l.done <- nil }()
			return l, nil
		}, 5*time.Millisecond)
	}()
	if e := <-first; e == nil {
		t.Fatal("expected first failure")
	}
	limit := time.After(time.Second)
	for calls.Load() < 3 {
		select {
		case <-limit:
			t.Fatal("never recovered")
		case <-time.After(time.Millisecond):
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("supervisor did not exit")
	}
}
func TestClosedLaneGenerationReplaced(t *testing.T) {
	old := newQueue()
	old.Close()
	l := &lane{queues: map[int]*edgeQueue{6001: old}}
	q := newQueue()
	defer q.Close()
	next := map[int]*edgeQueue{6001: q}
	l.current.Store(&next)
	go func() {
		c, e := q.Accept()
		if e == nil {
			claim(c)
			c.Close()
		}
	}()
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if ok, _ := l.dispatch(ctx, a, 6001, time.Now().Add(time.Second)); !ok {
		t.Fatal("new queue not used")
	}
}
func TestArvanEveryConfiguredEdge(t *testing.T) {
	ips := []string{"185.143.233.235", "185.143.234.5", "185.143.234.235", "185.143.233.5", "185.143.234.6"}
	var attempts int
	a, b := net.Pipe()
	defer b.Close()
	defer a.Close()
	c, e := tryEdges(context.Background(), ips, 0, func(ctx context.Context, ip string) (net.Conn, error) {
		attempts++
		if ip == ips[4] {
			return a, nil
		}
		return nil, io.EOF
	})
	if e != nil || c != a || attempts != 5 {
		t.Fatal(e, attempts)
	}
	attempts = 0
	_, e = tryEdges(context.Background(), ips, 0, func(context.Context, string) (net.Conn, error) { attempts++; return nil, &edgeStatus{403, "denied"} })
	if e == nil || attempts != 1 {
		t.Fatal("access denial retried", attempts, e)
	}
}
func TestCDNControlAlternateConfiguredDomain(t *testing.T) {
	p := pair{IP: "192.0.2.1", CDNPair: true, Split: true, Iran: "192.0.2.2", IranCF: "one.example", IranCDN2: "two.example", Until: time.Now().Add(time.Minute).Unix()}
	var seen []controlEndpoint
	e := p.beginCDNCapable(func(_ context.Context, q pair) error {
		seen = append(seen, q.cdnControl)
		if q.cdnControl.Host == "two.example" {
			return nil
		}
		return context.DeadlineExceeded
	})
	want := []controlEndpoint{{}, {}, {"one.example", 2096}, {"two.example", 2096}}
	if e != nil || !reflect.DeepEqual(seen, want) {
		t.Fatal(e, seen)
	}
}

func TestCDNOnlyNeverCallsRawControl(t *testing.T) {
	p := pair{IP: "192.0.2.1", CDNPair: true, Split: true, Iran: "192.0.2.2", IranCF: "one.example", IranCDN2: "two.example", Until: time.Now().Add(time.Minute).Unix()}
	var seen []controlEndpoint
	e := p.beginCDNOnly(func(_ context.Context, q pair) error {
		if q.back || q.viaCF || q.cdnControl.Port == 0 {
			t.Fatal("raw control attempted")
		}
		seen = append(seen, q.cdnControl)
		if q.cdnControl.Host == "two.example" {
			return nil
		}
		return context.DeadlineExceeded
	})
	want := []controlEndpoint{{"one.example", 2096}, {"two.example", 2096}}
	if e != nil || !reflect.DeepEqual(seen, want) {
		t.Fatal(e, seen)
	}
}
func TestCDNOnlyLegacyCodeFailsWithoutRawConnection(t *testing.T) {
	p := pair{IP: "192.0.2.1", Split: true, Iran: "192.0.2.2", IranCF: "one.example", Until: time.Now().Add(time.Minute).Unix()}
	// An old code without CDNPair cannot receive CDN control. Do not wait
	// indefinitely or silently fall back to direct TCP.
	e := p.beginCDNOnly(func(context.Context, pair) error { t.Fatal("unexpected network call"); return nil })
	if e == nil {
		t.Fatal("legacy code silently accepted")
	}
}
