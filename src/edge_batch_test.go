package main

import (
	"bytes"
	"io"
	"testing"
	"time"
)

func TestEdgeBatchClose(t *testing.T) {
	for _, full := range []bool{false, true} {
		q := newEdgeBatch()
		done := make(chan error, 1)
		if full {
			q.Write(make([]byte, 16384))
			go func() { _, e := q.Write([]byte{1}); done <- e }()
		} else {
			go func() { _, e := q.Read(make([]byte, 1)); done <- e }()
		}
		q.Close()
		select {
		case e := <-done:
			if e != io.ErrClosedPipe {
				t.Fatal(e)
			}
		case <-time.After(time.Second):
			t.Fatal("blocked")
		}
	}
}
func TestEdgeBatchDrain(t *testing.T) {
	q := newEdgeBatch()
	defer q.Close()
	data := bytes.Repeat([]byte("abcd123"), 50000)
	go func() { _, e := q.Write(data); q.finish(e) }()
	got, e := io.ReadAll(q)
	if e != nil || !bytes.Equal(got, data) {
		t.Fatal(e)
	}
}
