package main

import (
	"bytes"
	"io"
	"testing"
)

func TestScratch(t *testing.T) {
	b := acquireScratch()
	defer b.put()
	if len(*b.p) != 4096 {
		t.Fatal("initial size")
	}
	b.adjust(4096)
	b.adjust(4096)
	if len(*b.p) != copyBytes {
		t.Fatal("growth")
	}
	for range 16 {
		b.adjust(300)
	}
	if len(*b.p) != 4096 || largeInUse.Load() != 0 {
		t.Fatal("release")
	}
}
func TestRPCRecords(t *testing.T) {
	var wire bytes.Buffer
	w := rpcWriter{&wire}
	var all []byte
	for _, size := range []int{1, 128, 16384, 65536, 131072} {
		v := bytes.Repeat([]byte{byte(size)}, size)
		all = append(all, v...)
		if _, e := w.Write(v); e != nil {
			t.Fatal(e)
		}
	}
	got, e := io.ReadAll(&rpcReader{r: &wire})
	if e != nil || !bytes.Equal(all, got) {
		t.Fatal("round trip", e)
	}
	for _, bad := range [][]byte{{1, 0, 0, 0, 3, 10, 1, 0}, {0, 0, 0, 0, 3, 10, 1}, {0, 1, 0, 9, 10, 1, 0}} {
		if _, e := io.ReadAll(&rpcReader{r: bytes.NewReader(bad)}); e == nil {
			t.Fatal("bad record accepted")
		}
	}
}
