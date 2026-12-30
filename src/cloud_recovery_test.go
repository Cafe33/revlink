package main

import (
	"errors"
	"testing"
	"time"
)

func TestCloudRecovery34(t *testing.T) {
	if reverseCloudHandshakeWait(selection{CloudScout: true}) < 18*time.Second {
		t.Fatal("short handshake")
	}
	for _, rev := range []bool{false, true} {
		for _, miss := range []bool{false, true} {
			r, e := testCloudPorts("cf-ws", nil, rev, 20, func(port int, b byte) (sample, error) {
				if b == 4 && miss || b == 20 && port != 8443 {
					return sample{}, errors.New("timeout")
				}
				rate := 100.
				if port == 443 {
					rate = 200
				}
				return sample{RTT: 40, Down: rate, Up: rate}, nil
			})
			if e != nil || r.Edge != 8443 {
				t.Fatal(rev, miss, r, e)
			}
		}
	}
}

func TestCloudReverseAttempts(t *testing.T) {
	for _, mode := range []string{"cf-ws", "cf-grpc"} {
		for _, ok := range []bool{false, true} {
			short, long := 0, 0
			_, e := testCloudPorts(mode, nil, true, 20, func(port int, b byte) (sample, error) {
				if b == cloudScoutTicks {
					short++
				} else {
					long++
				}
				if ok && port == 2096 {
					return sample{Down: 10, Up: 10}, nil
				}
				return sample{}, errors.New("timeout")
			})
			if short != 6 || ok && (e != nil || long != 1) || !ok && (e == nil || long != 2) {
				t.Fatal(mode, ok, short, long, e)
			}
		}
	}
}
