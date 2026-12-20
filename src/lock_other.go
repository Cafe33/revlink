//go:build !linux

package main

func testLock() (func(), error) { return func() {}, nil }
