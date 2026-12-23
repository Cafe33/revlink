package main

import (
	"context"
	"crypto/tls"
	"golang.org/x/net/dns/dnsmessage"
	"net"
	"testing"
)

func TestEdgePickOrder(t *testing.T) {
	a := []edgeScore{{"failed", 2, 3, 1}, {"slow", 3, 75, 10}, {"stable", 3, 78, 1}}
	orderEdges(a)
	if a[0].ip != "stable" || a[2].good != 2 {
		t.Fatal(a)
	}
}
func TestEdgeHTTPSRecord(t *testing.T) {
	n := dnsmessage.MustNewName("example.org.")
	rr := &dnsmessage.HTTPSResource{SVCBResource: dnsmessage.SVCBResource{Priority: 1, Target: dnsmessage.MustNewName("."), Params: []dnsmessage.SVCParam{{Key: dnsmessage.SVCParamECH, Value: []byte{0, 1, 2}}}}}
	m := dnsmessage.Message{Header: dnsmessage.Header{Response: true}, Questions: []dnsmessage.Question{{Name: n, Type: dnsmessage.TypeHTTPS, Class: dnsmessage.ClassINET}}, Answers: []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: n, Class: dnsmessage.ClassINET}, Body: rr}}}
	data, e := m.Pack()
	if e != nil {
		t.Fatal(e)
	}
	var v dnsmessage.Message
	if e = v.Unpack(data); e != nil {
		t.Fatal(e)
	}
	ech, e := extractECH(v, n)
	if e != nil || len(ech) != 3 {
		t.Fatal(e)
	}
	if _, e = extractECH(v, dnsmessage.MustNewName("other.org.")); e == nil {
		t.Fatal("wrong name")
	}
	for _, mode := range []string{"cf-grpc", "cf-ws"} {
		ctx, cancel := context.WithCancel(context.WithValue(context.Background(), candidateKey{}, edgeChoice{[]string{"104.16.0.1"}, ech}))
		defer cancel()
		d, e := newLinkDialer(ctx, mode, "example.org:443", tls.Dialer{Config: &tls.Config{}, NetDialer: &net.Dialer{}}, nil)
		if e != nil {
			t.Fatal(e)
		}
		c := d.outerTLS()
		if c.ServerName != "example.org" || c.InsecureSkipVerify || len(c.EncryptedClientHelloConfigList) != 3 || c.MinVersion != tls.VersionTLS13 {
			t.Fatal("wrong config")
		}
		if _, e = d.webDial(ctx, "tcp", "other.org:443"); e == nil {
			t.Fatal("accepted other host")
		}
	}
}
