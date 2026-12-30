//go:build !linux

package main

import "context"

func routeKeys(context.Context, func(byte)) func() { return func() {} }
