package mtprotoedge

import (
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

func proxyPipe(t *testing.T, payload []byte) *proxyProtocolConn {
	t.Helper()
	client, server := net.Pipe()
	t.Cleanup(func() { _ = client.Close(); _ = server.Close() })
	go func() {
		_, _ = client.Write(payload)
		_ = client.Close()
	}()
	_ = server.SetReadDeadline(time.Now().Add(5 * time.Second))
	return newProxyProtocolConn(server)
}

func readAllConn(t *testing.T, c net.Conn) string {
	t.Helper()
	b, err := io.ReadAll(c)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return string(b)
}

func TestProxyProtocolV1(t *testing.T) {
	c := proxyPipe(t, []byte("PROXY TCP4 203.0.113.7 10.0.0.1 51234 443\r\n\xef\x01\x02"))
	if got := readAllConn(t, c); got != "\xef\x01\x02" {
		t.Fatalf("payload = %q", got)
	}
	if got := c.RemoteAddr().String(); got != "203.0.113.7:51234" {
		t.Fatalf("remote = %q", got)
	}
}

func TestProxyProtocolV1IPv6AndUnknown(t *testing.T) {
	c := proxyPipe(t, []byte("PROXY TCP6 2001:db8::5 2001:db8::1 4000 443\r\nabc"))
	if got := readAllConn(t, c); got != "abc" {
		t.Fatalf("payload = %q", got)
	}
	if got := c.RemoteAddr().String(); got != "[2001:db8::5]:4000" {
		t.Fatalf("remote = %q", got)
	}
	u := proxyPipe(t, []byte("PROXY UNKNOWN\r\nxyz"))
	if got := readAllConn(t, u); got != "xyz" {
		t.Fatalf("payload = %q", got)
	}
	if got := u.RemoteAddr().String(); got != "pipe" {
		t.Fatalf("UNKNOWN must keep the proxy address, got %q", got)
	}
}

func TestProxyProtocolV1Malformed(t *testing.T) {
	for _, header := range []string{
		"PROXY TCP4 not-an-ip 10.0.0.1 1 2\r\n",
		"PROXY TCP4 2001:db8::5 10.0.0.1 1 2\r\n",
		"PROXY TCP4 203.0.113.7 10.0.0.1 99999 2\r\n",
	} {
		c := proxyPipe(t, []byte(header+"payload"))
		if _, err := c.Read(make([]byte, 16)); err == nil {
			t.Fatalf("%q: want error", header)
		}
	}
}

func proxyV2Header(cmd, fam byte, body []byte) []byte {
	out := append([]byte{}, proxyV2Signature...)
	out = append(out, 0x20|cmd, fam, 0, 0)
	binary.BigEndian.PutUint16(out[14:16], uint16(len(body)))
	return append(out, body...)
}

func TestProxyProtocolV2(t *testing.T) {
	body := []byte{198, 51, 100, 9, 10, 0, 0, 1, 0x1f, 0x90, 0x01, 0xbb}
	c := proxyPipe(t, append(proxyV2Header(1, 0x11, body), []byte("hello")...))
	if got := readAllConn(t, c); got != "hello" {
		t.Fatalf("payload = %q", got)
	}
	if got := c.RemoteAddr().String(); got != "198.51.100.9:8080" {
		t.Fatalf("remote = %q", got)
	}

	body6 := make([]byte, 36)
	copy(body6, netip.MustParseAddr("2001:db8::9").AsSlice())
	binary.BigEndian.PutUint16(body6[32:34], 7000)
	// TLVs after the addresses are skipped.
	body6 = append(body6, 0x04, 0x00, 0x01, 0xff)
	c6 := proxyPipe(t, append(proxyV2Header(1, 0x21, body6), []byte("v6")...))
	if got := readAllConn(t, c6); got != "v6" {
		t.Fatalf("payload = %q", got)
	}
	if got := c6.RemoteAddr().String(); got != "[2001:db8::9]:7000" {
		t.Fatalf("remote = %q", got)
	}

	local := proxyPipe(t, append(proxyV2Header(0, 0x00, nil), []byte("hc")...))
	if got := readAllConn(t, local); got != "hc" {
		t.Fatalf("payload = %q", got)
	}
	if got := local.RemoteAddr().String(); got != "pipe" {
		t.Fatalf("LOCAL must keep the proxy address, got %q", got)
	}
}

func TestProxyProtocolPassthroughWithoutHeader(t *testing.T) {
	for _, payload := range []string{"GET /apiws HTTP/1.1\r\n\r\n", "POST /x HTTP/1.1\r\n\r\n", "\xef\xef\xef\xef data"} {
		c := proxyPipe(t, []byte(payload))
		if got := readAllConn(t, c); got != payload {
			t.Fatalf("payload = %q, want %q", got, payload)
		}
		if got := c.RemoteAddr().String(); got != "pipe" {
			t.Fatalf("remote = %q", got)
		}
	}
}

type fakeListener struct {
	conns chan net.Conn
}

func (l *fakeListener) Accept() (net.Conn, error) { return <-l.conns, nil }
func (l *fakeListener) Close() error              { return nil }
func (l *fakeListener) Addr() net.Addr            { return &net.TCPAddr{} }

type addrConn struct {
	net.Conn
	remote net.Addr
}

func (c addrConn) RemoteAddr() net.Addr { return c.remote }

func TestProxyProtocolListenerTrustsOnlyConfiguredNetworks(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	inner := &fakeListener{conns: make(chan net.Conn, 2)}
	ln := &proxyProtocolListener{Listener: inner, trusted: trusted}

	_, s1 := net.Pipe()
	inner.conns <- addrConn{Conn: s1, remote: &net.TCPAddr{IP: net.IPv4(198, 51, 100, 1), Port: 1}}
	c, _ := ln.Accept()
	if _, ok := c.(*proxyProtocolConn); ok {
		t.Fatal("an untrusted peer must not get PROXY protocol parsing")
	}
	_, s2 := net.Pipe()
	inner.conns <- addrConn{Conn: s2, remote: &net.TCPAddr{IP: net.IPv4(10, 1, 2, 3), Port: 1}}
	c, _ = ln.Accept()
	if _, ok := c.(*proxyProtocolConn); !ok {
		t.Fatal("a trusted peer must get PROXY protocol parsing")
	}
}

func TestForwardedClientIP(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("172.16.0.0/12"), netip.MustParsePrefix("127.0.0.1/32")}
	cases := []struct {
		xff, realIP, want string
	}{
		{"203.0.113.5", "", "203.0.113.5"},
		// A client-supplied first hop is ignored: the rightmost untrusted
		// address is what the trusted proxy saw.
		{"1.1.1.1, 203.0.113.5, 172.17.0.2", "", "203.0.113.5"},
		{"", "198.51.100.4", "198.51.100.4"},
		{"172.17.0.2", "198.51.100.4", "198.51.100.4"},
		{"", "", ""},
	}
	for _, tc := range cases {
		h := http.Header{}
		if tc.xff != "" {
			h.Set("X-Forwarded-For", tc.xff)
		}
		if tc.realIP != "" {
			h.Set("X-Real-IP", tc.realIP)
		}
		got, ok := forwardedClientIP(h, trusted)
		if tc.want == "" {
			if ok {
				t.Fatalf("%+v: want none, got %v", tc, got)
			}
			continue
		}
		if !ok || got.String() != tc.want {
			t.Fatalf("%+v: got %v %v", tc, got, ok)
		}
	}
}

func TestTrustedProxyHandlerOverridesHijackedRemoteAddr(t *testing.T) {
	var hijackedRemote, requestRemote string
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestRemote = r.RemoteAddr
		h, ok := w.(http.Hijacker)
		if !ok {
			t.Error("writer must stay hijackable")
			return
		}
		c, rw, err := h.Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		hijackedRemote = c.RemoteAddr().String()
		_, _ = rw.WriteString("HTTP/1.1 204 No Content\r\n\r\n")
		_ = rw.Flush()
		_ = c.Close()
	})
	trusted := []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128")}
	srv := httptest.NewServer(trustedProxyHandler(inner, trusted))
	defer srv.Close()

	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/apiws", nil)
	req.Header.Set("X-Forwarded-For", "203.0.113.77")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if hijackedRemote != "203.0.113.77:0" || requestRemote != "203.0.113.77:0" {
		t.Fatalf("hijacked=%q request=%q", hijackedRemote, requestRemote)
	}

	// Not a trusted peer: headers are ignored.
	srv2 := httptest.NewServer(trustedProxyHandler(inner, []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}))
	defer srv2.Close()
	req2, _ := http.NewRequest(http.MethodGet, srv2.URL+"/apiws", nil)
	req2.Header.Set("X-Forwarded-For", "203.0.113.77")
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp2.Body.Close()
	if hijackedRemote == "203.0.113.77:0" {
		t.Fatal("an untrusted peer's X-Forwarded-For must be ignored")
	}
}
