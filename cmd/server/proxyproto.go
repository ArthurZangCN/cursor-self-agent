package main

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"time"
)

// proxyV2Sig is the 12-byte prefix of a PROXY protocol v2 header.
var proxyV2Sig = []byte{0x0d, 0x0a, 0x0d, 0x0a, 0x00, 0x0d, 0x0a, 0x51, 0x55, 0x49, 0x54, 0x0a}

// proxyListener reads an optional PROXY protocol v2 header and exposes the
// real client address. Bytes that are not that header are left for HTTP.
type proxyListener struct {
	net.Listener
}

func (l *proxyListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	wrapped, err := acceptProxy(conn)
	if err != nil {
		conn.Close()
		return nil, err
	}
	return wrapped, nil
}

type bufConn struct {
	net.Conn
	r      *bufio.Reader
	remote net.Addr
}

func (c *bufConn) Read(p []byte) (int, error) { return c.r.Read(p) }

func (c *bufConn) RemoteAddr() net.Addr {
	if c.remote != nil {
		return c.remote
	}
	return c.Conn.RemoteAddr()
}

func acceptProxy(conn net.Conn) (net.Conn, error) {
	reader := bufio.NewReader(conn)
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	sig, err := reader.Peek(len(proxyV2Sig))
	_ = conn.SetReadDeadline(time.Time{})
	wrapped := &bufConn{Conn: conn, r: reader}
	if err != nil || !bytes.Equal(sig, proxyV2Sig) {
		return wrapped, nil
	}
	if _, err = reader.Discard(len(proxyV2Sig)); err != nil {
		return nil, err
	}
	head := make([]byte, 4)
	if _, err = io.ReadFull(reader, head); err != nil {
		return nil, err
	}
	version := head[0] >> 4
	command := head[0] & 0x0f
	family := head[1] >> 4
	length := int(binary.BigEndian.Uint16(head[2:4]))
	if version != 2 || length > 4096 {
		return nil, io.ErrUnexpectedEOF
	}
	block := make([]byte, length)
	if _, err = io.ReadFull(reader, block); err != nil {
		return nil, err
	}
	if command == 1 {
		if addr := proxyAddr(family, block); addr != nil {
			wrapped.remote = addr
		}
	}
	return wrapped, nil
}

func proxyAddr(family byte, block []byte) net.Addr {
	switch family {
	case 1: // IPv4
		if len(block) < 12 {
			return nil
		}
		ip := net.IP(block[0:4])
		port := binary.BigEndian.Uint16(block[8:10])
		return &net.TCPAddr{IP: ip, Port: int(port)}
	case 2: // IPv6
		if len(block) < 36 {
			return nil
		}
		ip := net.IP(block[0:16])
		port := binary.BigEndian.Uint16(block[32:34])
		return &net.TCPAddr{IP: ip, Port: int(port)}
	default:
		return nil
	}
}

func proxyV2Header(src net.IP, srcPort int, dst net.IP, dstPort int) []byte {
	ip4 := src.To4()
	dst4 := dst.To4()
	if ip4 == nil || dst4 == nil {
		return nil
	}
	block := make([]byte, 12)
	copy(block[0:4], ip4)
	copy(block[4:8], dst4)
	binary.BigEndian.PutUint16(block[8:10], uint16(srcPort))
	binary.BigEndian.PutUint16(block[10:12], uint16(dstPort))
	head := []byte{0x21, 0x11, 0, 12}
	out := append(append([]byte{}, proxyV2Sig...), head...)
	return append(out, block...)
}
