package mtprotoedge

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// Real client address behind proxies (docs/login-history-and-ip-bans.md).
//
// Both mechanisms are off by default and only ever trust a configured list of
// proxy networks, so a client connecting directly can never forge its
// address:
//
//   - PROXY protocol v1/v2 on the MTProto listener
//     (Options.ProxyProtocolTrusted): a TCP forwarder in front of the server
//     (haproxy, nginx stream with proxy_protocol on, ...) prepends the client
//     address. Only connections from a trusted network are parsed; anyone
//     else is served as is.
//   - X-Real-IP / X-Forwarded-For on the WebSocket upgrade
//     (Options.WebSocketTrustedProxies): the HTTP reverse proxy in front of
//     the web client (NPM/nginx) passes the browser's address.

var errProxyHeader = errors.New("mtprotoedge: malformed PROXY protocol header")

const (
	proxyV1MaxLine   = 107
	proxyV2MaxLength = 512
)

var proxyV2Signature = []byte("\r\n\r\n\x00\r\nQUIT\n")

// wrapProxyProtocol enables PROXY protocol parsing for connections from the
// trusted networks; with none configured it returns ln unchanged.
func (s *Server) wrapProxyProtocol(ln net.Listener) net.Listener {
	if len(s.proxyProtocolTrusted) == 0 {
		return ln
	}
	return &proxyProtocolListener{Listener: ln, trusted: s.proxyProtocolTrusted}
}

type proxyProtocolListener struct {
	net.Listener
	trusted []netip.Prefix
}

func (l *proxyProtocolListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	if !addrTrusted(c.RemoteAddr(), l.trusted) {
		return c, nil
	}
	return newProxyProtocolConn(c), nil
}

// proxyProtocolConn parses the PROXY header lazily, on the first Read, so a
// slow proxy cannot stall Accept; the caller's read deadline bounds it. A
// connection from a trusted proxy that does not start with a PROXY header
// (a health check, say) is served unchanged. RemoteAddr reports the client
// address once the header is read.
type proxyProtocolConn struct {
	net.Conn
	once   sync.Once
	br     *bufio.Reader
	err    error
	remote atomic.Pointer[net.TCPAddr]
}

func newProxyProtocolConn(c net.Conn) *proxyProtocolConn {
	return &proxyProtocolConn{Conn: c, br: bufio.NewReaderSize(c, 16+proxyV2MaxLength)}
}

func (c *proxyProtocolConn) Read(p []byte) (int, error) {
	c.once.Do(c.readHeader)
	if c.err != nil {
		return 0, c.err
	}
	if c.br != nil {
		if c.br.Buffered() > 0 {
			return c.br.Read(p)
		}
		c.br = nil
	}
	return c.Conn.Read(p)
}

func (c *proxyProtocolConn) RemoteAddr() net.Addr {
	if a := c.remote.Load(); a != nil {
		return a
	}
	return c.Conn.RemoteAddr()
}

func (c *proxyProtocolConn) readHeader() {
	first, err := c.br.Peek(1)
	if err != nil {
		c.err = err
		return
	}
	var addr *net.TCPAddr
	switch first[0] {
	case 'P':
		addr, err = readProxyV1(c.br)
	case '\r':
		addr, err = readProxyV2(c.br)
	default:
		return
	}
	if err != nil {
		c.err = err
		return
	}
	if addr != nil {
		c.remote.Store(addr)
	}
}

// readProxyV1 parses "PROXY TCP4|TCP6|UNKNOWN src dst sport dport\r\n". A
// stream that merely starts with 'P' (an HTTP POST) is left untouched.
func readProxyV1(br *bufio.Reader) (*net.TCPAddr, error) {
	head, err := br.Peek(6)
	if err != nil || string(head) != "PROXY " {
		return nil, nil
	}
	var line []byte
	for n := 8; ; n++ {
		buf, err := br.Peek(n)
		if err != nil {
			return nil, err
		}
		if bytes.HasSuffix(buf, []byte("\r\n")) {
			line = buf
			break
		}
		if n >= proxyV1MaxLine {
			return nil, errProxyHeader
		}
	}
	if _, err := br.Discard(len(line)); err != nil {
		return nil, err
	}
	fields := strings.Fields(strings.TrimSuffix(string(line), "\r\n"))
	if len(fields) < 2 {
		return nil, errProxyHeader
	}
	if fields[1] == "UNKNOWN" {
		return nil, nil
	}
	if len(fields) != 6 || (fields[1] != "TCP4" && fields[1] != "TCP6") {
		return nil, errProxyHeader
	}
	ip, err := netip.ParseAddr(fields[2])
	if err != nil || (fields[1] == "TCP4") != ip.Unmap().Is4() {
		return nil, errProxyHeader
	}
	port, err := strconv.ParseUint(fields[4], 10, 16)
	if err != nil {
		return nil, errProxyHeader
	}
	return net.TCPAddrFromAddrPort(netip.AddrPortFrom(ip.Unmap(), uint16(port))), nil
}

// readProxyV2 parses the binary header. LOCAL commands and non-IP address
// families keep the proxy's own address.
func readProxyV2(br *bufio.Reader) (*net.TCPAddr, error) {
	head, err := br.Peek(16)
	if err != nil {
		if errors.Is(err, bufio.ErrBufferFull) {
			return nil, errProxyHeader
		}
		// A short stream that is not a PROXY header: let the protocol
		// detection see it.
		if len(head) < 12 || !bytes.Equal(head[:12], proxyV2Signature) {
			return nil, nil
		}
		return nil, err
	}
	if !bytes.Equal(head[:12], proxyV2Signature) {
		return nil, nil
	}
	verCmd, fam := head[12], head[13]
	length := int(binary.BigEndian.Uint16(head[14:16]))
	if verCmd>>4 != 2 || length > proxyV2MaxLength {
		return nil, errProxyHeader
	}
	full, err := br.Peek(16 + length)
	if err != nil {
		return nil, err
	}
	body := full[16:]
	var addr *net.TCPAddr
	if verCmd&0x0f == 1 {
		switch fam >> 4 {
		case 1: // AF_INET
			if len(body) < 12 {
				return nil, errProxyHeader
			}
			ip := netip.AddrFrom4([4]byte(body[0:4]))
			addr = net.TCPAddrFromAddrPort(netip.AddrPortFrom(ip, binary.BigEndian.Uint16(body[8:10])))
		case 2: // AF_INET6
			if len(body) < 36 {
				return nil, errProxyHeader
			}
			ip := netip.AddrFrom16([16]byte(body[0:16])).Unmap()
			addr = net.TCPAddrFromAddrPort(netip.AddrPortFrom(ip, binary.BigEndian.Uint16(body[32:34])))
		}
	} else if verCmd&0x0f != 0 {
		return nil, errProxyHeader
	}
	if _, err := br.Discard(16 + length); err != nil {
		return nil, err
	}
	return addr, nil
}

// trustedProxyHandler takes the client address from X-Real-IP or
// X-Forwarded-For when the request comes from a trusted proxy, and hands it
// to the WebSocket connection through the hijacked net.Conn's RemoteAddr
// (coder/websocket reports the hijacked conn's address).
func trustedProxyHandler(next http.Handler, trusted []netip.Prefix) http.Handler {
	if len(trusted) == 0 {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer, err := netip.ParseAddrPort(r.RemoteAddr)
		if err != nil || !prefixesContain(trusted, peer.Addr()) {
			next.ServeHTTP(w, r)
			return
		}
		client, ok := forwardedClientIP(r.Header, trusted)
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		addr := net.TCPAddrFromAddrPort(netip.AddrPortFrom(client, 0))
		r.RemoteAddr = addr.String()
		next.ServeHTTP(&realIPResponseWriter{ResponseWriter: w, remote: addr}, r)
	})
}

// forwardedClientIP returns the first untrusted address of X-Forwarded-For
// read from the right (the one the outermost trusted proxy saw), else
// X-Real-IP.
func forwardedClientIP(h http.Header, trusted []netip.Prefix) (netip.Addr, bool) {
	var hops []string
	for _, v := range h.Values("X-Forwarded-For") {
		hops = append(hops, strings.Split(v, ",")...)
	}
	for i := len(hops) - 1; i >= 0; i-- {
		ip, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			break
		}
		ip = ip.Unmap()
		if !prefixesContain(trusted, ip) {
			return ip, true
		}
	}
	if v := strings.TrimSpace(h.Get("X-Real-IP")); v != "" {
		if ip, err := netip.ParseAddr(v); err == nil {
			return ip.Unmap(), true
		}
	}
	return netip.Addr{}, false
}

type realIPResponseWriter struct {
	http.ResponseWriter
	remote net.Addr
}

func (w *realIPResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *realIPResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, fmt.Errorf("mtprotoedge: response writer does not support hijacking")
	}
	c, rw, err := h.Hijack()
	if err != nil {
		return nil, nil, err
	}
	return &remoteAddrConn{Conn: c, remote: w.remote}, rw, nil
}

func (w *realIPResponseWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

type remoteAddrConn struct {
	net.Conn
	remote net.Addr
}

func (c *remoteAddrConn) RemoteAddr() net.Addr { return c.remote }

func addrTrusted(a net.Addr, trusted []netip.Prefix) bool {
	if a == nil {
		return false
	}
	ap, err := netip.ParseAddrPort(a.String())
	if err != nil {
		return false
	}
	return prefixesContain(trusted, ap.Addr())
}

func prefixesContain(prefixes []netip.Prefix, ip netip.Addr) bool {
	ip = ip.Unmap()
	for _, p := range prefixes {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}
