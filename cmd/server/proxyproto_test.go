package main

import (
	"net"
	"testing"
	"time"
)

func TestProxyHeaderRewritesClientAddress(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	header := proxyV2Header(net.ParseIP("203.0.113.9"), 44321, net.ParseIP("198.51.100.2"), 8787)
	payload := []byte("GET /health")
	go func() {
		_, _ = client.Write(append(header, payload...))
	}()
	wrapped, err := acceptProxy(server)
	if err != nil {
		t.Fatal(err)
	}
	if got := wrapped.RemoteAddr().String(); got != "203.0.113.9:44321" {
		t.Fatalf("remote %s", got)
	}
	buf := make([]byte, len(payload))
	_ = wrapped.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err = wrapped.Read(buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != string(payload) {
		t.Fatalf("payload %q", buf)
	}
}

func TestPlainConnectionKeepsItsAddress(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	payload := []byte("GET /health HTTP/1.1\r\nHost: x\r\n\r\n")
	go func() {
		_, _ = client.Write(payload)
	}()
	wrapped, err := acceptProxy(server)
	if err != nil {
		t.Fatal(err)
	}
	if wrapped.RemoteAddr().String() != server.RemoteAddr().String() {
		t.Fatalf("remote changed to %s", wrapped.RemoteAddr())
	}
	buf := make([]byte, len(payload))
	_ = wrapped.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err = wrapped.Read(buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != string(payload) {
		t.Fatalf("payload %q", buf)
	}
}
