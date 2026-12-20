package main

import (
	"fmt"
	"golang.org/x/sys/unix"
	"os"
)

func testLock() (func(), error) {
	f, e := os.OpenFile(stateRoot+"/.benchmark.lock", os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, e
	}
	if e = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); e != nil {
		f.Close()
		return nil, fmt.Errorf("another route test is running: %w", e)
	}
	return func() { f.Close() }, nil
}
