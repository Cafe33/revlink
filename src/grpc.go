package main

import (
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"sync"
)

const rpcPath = "/revlink.v1.Link/Relay"
const rpcLimit = 65536

var rpcFrames = sync.Pool{New: func() any { return new([rpcLimit + 10]byte) }}

type rpcWriter struct{ w io.Writer }

func (g rpcWriter) Write(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	if len(b) > rpcLimit {
		total := 0
		for len(b) > 0 {
			n, e := g.Write(b[:min(len(b), rpcLimit)])
			total += n
			if e != nil {
				return total, e
			}
			b = b[n:]
		}
		return total, nil
	}
	if len(b) <= 1024 {
		frame := tinyRPC.Get().(*[1034]byte)
		n, err := g.frame(b, frame[:])
		tinyRPC.Put(frame)
		return n, err
	}
	if len(b) <= 4096 {
		frame := smallRPC.Get().(*[4106]byte)
		defer smallRPC.Put(frame)
		return g.frame(b, frame[:])
	}
	if len(b) <= recordBytes {
		frame := recordRPC.Get().(*[recordBytes + 10]byte)
		n, err := g.frame(b, frame[:])
		recordRPC.Put(frame)
		return n, err
	}
	frame := rpcFrames.Get().(*[rpcLimit + 10]byte)
	defer rpcFrames.Put(frame)
	return g.frame(b, frame[:])
}

var tinyRPC = sync.Pool{New: func() any { return new([1034]byte) }}
var smallRPC = sync.Pool{New: func() any { return new([4106]byte) }}
var recordRPC = sync.Pool{New: func() any { return new([recordBytes + 10]byte) }}

func (g rpcWriter) frame(b, frame []byte) (int, error) {
	frame[0] = 0
	frame[5] = 10
	n := binary.PutUvarint(frame[6:], uint64(len(b)))
	binary.BigEndian.PutUint32(frame[1:5], uint32(n+1+len(b)))
	size := 6 + n + copy(frame[6+n:], b)
	w, err := g.w.Write(frame[:size])
	if err == nil && w != size {
		err = io.ErrShortWrite
	}
	return max(0, w-6-n), err
}

type rpcReader struct {
	r      io.Reader
	left   int
	header [6]byte
	varint [3]byte
}

func (g *rpcReader) Read(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	if g.left == 0 {
		h := &g.header
		if _, e := io.ReadFull(g.r, h[:]); e != nil {
			return 0, e
		}
		length := binary.BigEndian.Uint32(h[1:5])
		if h[0] != 0 || h[5] != 10 || length < 3 || length > rpcLimit+4 {
			return 0, errors.New("bad RPC header")
		}
		v := &g.varint
		for i := range v {
			if _, e := io.ReadFull(g.r, v[i:i+1]); e != nil {
				return 0, io.ErrUnexpectedEOF
			}
			if v[i] < 128 {
				size, n := binary.Uvarint(v[:i+1])
				if n != i+1 || size == 0 || size > rpcLimit || size+uint64(i+2) != uint64(length) {
					return 0, errors.New("bad RPC length")
				}
				g.left = int(size)
				break
			}
		}
		if g.left == 0 {
			return 0, errors.New("bad RPC varint")
		}
	}
	n, e := g.r.Read(b[:min(g.left, len(b))])
	g.left -= n
	if e == io.EOF && g.left > 0 {
		e = io.ErrUnexpectedEOF
	}
	return n, e
}
func rpcRequest(r *http.Request) bool {
	return r.ProtoMajor == 2 && r.Method == "POST" && r.URL.Path == rpcPath && r.Header.Get("Content-Type") == "application/grpc+proto" && r.Header.Get("Te") == "trailers"
}
