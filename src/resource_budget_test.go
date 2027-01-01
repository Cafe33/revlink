package main

import "testing"

func TestSharedProcessLimit(t *testing.T) {
	for _, tc := range []struct {
		ram, workers int
		low          bool
		want         int
	}{
		{1024, 1, false, 128},
		{1024, 8, false, 64},
		{1024, 32, false, 32},
		{4096, 1, true, 128},
		{4096, 1, false, 256},
		{512, 16, true, 32},
		{0, 1, true, 32},
	} {
		got := sharedProcessLimit(int64(tc.ram)*mib, tc.workers, tc.low)
		if got != int64(tc.want)*mib {
			t.Errorf("%+v: got %d MiB", tc, got/mib)
		}
	}
}

func TestVersionedWorkerNames(t *testing.T) {
	for _, name := range []string{"revlink", "revlink-v4515-l", "revlink-v462-li"} {
		if !isRevlinkWorker(name) {
			t.Errorf("missed worker %s", name)
		}
	}
	for _, name := range []string{"bash", "revlink-helper", "other"} {
		if isRevlinkWorker(name) {
			t.Errorf("unexpected worker %s", name)
		}
	}
}
