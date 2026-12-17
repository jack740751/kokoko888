package core

import (
	"crypto/tls"
	"net"
	"testing"
	"time"
)

func TestSNIGate(t *testing.T) {
	// upstream echo server
	up, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer up.Close()
	go func() {
		for {
			c, err := up.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				buf := make([]byte, 8192)
				n := 0
				for {
					m, err := c.Read(buf[n:])
					n += m
					if err != nil || n >= 1508 {
						break
					}
				}
				_, _ = c.Write(buf[:n])
				_ = c.Close()
			}(c)
		}
	}()
	g, err := startSNIGate("127.0.0.1:0", up.Addr().String(), "alibabacloud.com")
	if err != nil {
		t.Fatal(err)
	}
	defer g.close()
	addr := g.ln.Addr().String()

	// wrong SNI: reset, no data back
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 3 * time.Second}, "tcp", addr,
		&tls.Config{ServerName: "a-hk-1218-2.905678.xyz", InsecureSkipVerify: true})
	if err == nil {
		_ = conn.Close()
		t.Fatal("wrong SNI should be reset")
	}

	// right SNI: forwarded (echo returns our ClientHello bytes)
	raw, err := net.DialTimeout("tcp", addr, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	hello := buildClientHello(t, "alibabacloud.com")
	if _, err := raw.Write(hello); err != nil {
		t.Fatal(err)
	}
	_ = raw.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, len(hello))
	n := 0
	for n < len(hello) {
		m, err := raw.Read(buf[n:])
		if err != nil {
			t.Fatalf("read echo: %v", err)
		}
		n += m
	}
	if string(buf) != string(hello) {
		t.Fatal("echo mismatch")
	}
}

func buildClientHello(t *testing.T, sni string) []byte {
	t.Helper()
	// Capture a real ClientHello by dialing a pipe.
	client, server := net.Pipe()
	go func() {
		c := tls.Client(client, &tls.Config{ServerName: sni, InsecureSkipVerify: true})
		_ = c.Handshake()
	}()
	_ = server.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 4096)
	n, err := server.Read(buf)
	if err != nil {
		t.Fatal(err)
	}
	_ = server.Close()
	_ = client.Close()
	return buf[:n]
}
