package main

import (
	"net"
	"sync"
)

type managedListener struct {
	*net.TCPListener
	mu        sync.Mutex
	accepting sync.WaitGroup
	retired   bool
	sessions  map[*customerSession]bool
}
type customerSession struct {
	*net.TCPConn
	owner *managedListener
}

func trackPort(l net.Listener) net.Listener {
	t, ok := l.(*net.TCPListener)
	if !ok {
		return l
	}
	return &managedListener{TCPListener: t, sessions: make(map[*customerSession]bool)}
}
func (l *managedListener) Accept() (net.Conn, error) {
	l.mu.Lock()
	if l.retired {
		l.mu.Unlock()
		return nil, net.ErrClosed
	}
	l.accepting.Add(1)
	l.mu.Unlock()
	defer l.accepting.Done()
	c, e := l.AcceptTCP()
	if e != nil {
		return nil, e
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.retired {
		c.SetLinger(0)
		c.Close()
		return nil, net.ErrClosed
	}
	s := &customerSession{c, l}
	l.sessions[s] = true
	return s, nil
}
func (c *customerSession) Close() error {
	e := c.TCPConn.Close()
	c.owner.mu.Lock()
	delete(c.owner.sessions, c)
	c.owner.mu.Unlock()
	return e
}
func (l *managedListener) retire() {
	l.mu.Lock()
	l.retired = true
	l.mu.Unlock()
	l.Close()
	l.accepting.Wait()
	l.mu.Lock()
	sessions := l.sessions
	l.sessions = nil
	l.mu.Unlock()
	for c := range sessions {
		c.SetLinger(0)
		c.Close()
	}
}
