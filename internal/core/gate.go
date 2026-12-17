package core

import (
	"encoding/binary"
	"io"
	"net"
	"strings"
	"time"
)

// sniGate fronts the AnyTLS inbound: it peeks at the TLS ClientHello
// and only forwards connections whose SNI matches the node server
// name. Browsers and scanners hitting the node domain (wrong SNI) get
// an immediate reset instead of the self-signed certificate, matching
// Soga's behaviour of simply not answering non-AnyTLS probes.
type sniGate struct {
	ln       net.Listener
	upstream string
	sni      string
}

func startSNIGate(listenAddr, upstream, sni string) (*sniGate, error) {
	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return nil, err
	}
	g := &sniGate{ln: ln, upstream: upstream, sni: strings.ToLower(sni)}
	go g.acceptLoop()
	return g, nil
}

func (g *sniGate) close() { _ = g.ln.Close() }

func (g *sniGate) acceptLoop() {
	for {
		conn, err := g.ln.Accept()
		if err != nil {
			return
		}
		go g.handle(conn)
	}
}

func (g *sniGate) handle(client net.Conn) {
	_ = client.SetReadDeadline(time.Now().Add(10 * time.Second))
	header := make([]byte, 5)
	if _, err := io.ReadFull(client, header); err != nil {
		resetConn(client)
		return
	}
	// TLS handshake record: type 22, version 3.x
	if header[0] != 22 || header[1] != 3 {
		resetConn(client)
		return
	}
	recLen := int(binary.BigEndian.Uint16(header[3:5]))
	if recLen <= 0 || recLen > 16384 {
		resetConn(client)
		return
	}
	body := make([]byte, recLen)
	if _, err := io.ReadFull(client, body); err != nil {
		resetConn(client)
		return
	}
	sni, ok := parseClientHelloSNI(body)
	if !ok || !strings.EqualFold(sni, g.sni) {
		resetConn(client)
		return
	}
	_ = client.SetReadDeadline(time.Time{})
	up, err := net.DialTimeout("tcp", g.upstream, 5*time.Second)
	if err != nil {
		_ = client.Close()
		return
	}
	if _, err := up.Write(header); err != nil {
		_ = up.Close()
		_ = client.Close()
		return
	}
	if _, err := up.Write(body); err != nil {
		_ = up.Close()
		_ = client.Close()
		return
	}
	go func() {
		_, _ = io.Copy(up, client)
		_ = up.Close()
		_ = client.Close()
	}()
	_, _ = io.Copy(client, up)
	_ = up.Close()
	_ = client.Close()
}

func resetConn(c net.Conn) {
	if tc, ok := c.(*net.TCPConn); ok {
		_ = tc.SetLinger(0)
	}
	_ = c.Close()
}

// parseClientHelloSNI extracts the server_name from a TLS ClientHello
// handshake body (without the 5-byte record header).
func parseClientHelloSNI(b []byte) (string, bool) {
	// Handshake header: type(1)=1, length(3)
	if len(b) < 4 || b[0] != 1 {
		return "", false
	}
	b = b[4:]
	// client_version(2) + random(32)
	if len(b) < 34 {
		return "", false
	}
	b = b[34:]
	// session_id
	if len(b) < 1 {
		return "", false
	}
	sidLen := int(b[0])
	b = b[1:]
	if len(b) < sidLen {
		return "", false
	}
	b = b[sidLen:]
	// cipher_suites
	if len(b) < 2 {
		return "", false
	}
	csLen := int(binary.BigEndian.Uint16(b[:2]))
	b = b[2:]
	if len(b) < csLen {
		return "", false
	}
	b = b[csLen:]
	// compression_methods
	if len(b) < 1 {
		return "", false
	}
	cmLen := int(b[0])
	b = b[1:]
	if len(b) < cmLen {
		return "", false
	}
	b = b[cmLen:]
	// extensions
	if len(b) < 2 {
		return "", false
	}
	extLen := int(binary.BigEndian.Uint16(b[:2]))
	b = b[2:]
	if len(b) < extLen {
		extLen = len(b)
	}
	b = b[:extLen]
	for len(b) >= 4 {
		extType := binary.BigEndian.Uint16(b[:2])
		extDataLen := int(binary.BigEndian.Uint16(b[2:4]))
		b = b[4:]
		if len(b) < extDataLen {
			return "", false
		}
		data := b[:extDataLen]
		b = b[extDataLen:]
		if extType != 0 { // server_name
			continue
		}
		// server_name_list: list_len(2), then entries type(1)+len(2)+name
		if len(data) < 2 {
			return "", false
		}
		data = data[2:]
		for len(data) >= 3 {
			nameType := data[0]
			nameLen := int(binary.BigEndian.Uint16(data[1:3]))
			data = data[3:]
			if len(data) < nameLen {
				return "", false
			}
			if nameType == 0 {
				return string(data[:nameLen]), true
			}
			data = data[nameLen:]
		}
		return "", false
	}
	return "", false
}
