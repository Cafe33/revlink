package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

func sshTarget32(out io.Writer) error {
	l, e := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if e != nil {
		return e
	}
	defer l.Close()
	var key [16]byte
	if _, e = rand.Read(key[:]); e != nil {
		return e
	}
	token := fmt.Sprintf("%x", key)
	if _, e = fmt.Fprintln(out, l.Addr().(*net.TCPAddr).Port, token); e != nil {
		return e
	}
	l.SetDeadline(time.Now().Add(50 * time.Second))
	var wg sync.WaitGroup
	for i := 0; i < 33; i++ {
		c, err := l.Accept()
		if err != nil {
			return err
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer c.Close()
			c.SetReadDeadline(time.Now().Add(5 * time.Second))
			var b [32]byte
			if _, err := io.ReadFull(c, b[:]); err == nil && subtle.ConstantTimeCompare(b[:], []byte(token)) == 1 {
				serveSample(c, "tcp")
			}
		}()
	}
	wg.Wait()
	return nil
}
func sshRank(f *sshFarm) (sample, error) {
	r := sample{Mode: "ssh32"}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	defer f.close()
	stop := context.AfterFunc(ctx, f.close)
	defer stop()
	c, e := f.client(ctx)
	if e != nil {
		return r, e
	}
	s, e := c.NewSession()
	if e != nil {
		return r, e
	}
	defer s.Close()
	out, e := s.StdoutPipe()
	if e != nil {
		return r, e
	}
	if e = s.Start("/opt/revlink-v42/revlink ssh32-target"); e != nil {
		return r, e
	}
	line, e := bufio.NewReader(io.LimitReader(out, 128)).ReadString('\n')
	a := strings.Fields(line)
	if e != nil || len(a) != 2 || !sshPort(a[0]) || len(a[1]) != 32 {
		return r, fmt.Errorf("SSH target unavailable; check remote binary and exec access")
	}
	return parallelCapacity(r, 72, func() (net.Conn, error) {
		conn, err := f.open(ctx, a[0])
		if err != nil {
			return nil, err
		}
		if _, err = io.WriteString(conn, a[1]); err != nil {
			conn.Close()
			return nil, err
		}
		return conn, nil
	})
}
