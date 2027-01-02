package main

import (
	"errors"
	"fmt"
)

// A route is usable only after an authenticated bidirectional data test.
// Stop on the first usable result; do not rank, repeat, or test other ports.
func firstSuccessfulCDN(todo []probe, test func(int, probe) (sample, error)) (sample, bool, error) {
	var faults []error
	for i, v := range todo {
		r, err := test(i, v)
		if errors.Is(err, errFinish) {
			return sample{}, false, nil
		}
		if err == nil && r.score() > 0 {
			return r, true, nil
		}
		if err == nil {
			err = errors.New("no bidirectional throughput")
		}
		faults = append(faults, fmt.Errorf("%s: %w", label(v.m), err))
	}
	return sample{}, false, fmt.Errorf("no working CDN route: %w", errors.Join(faults...))
}
