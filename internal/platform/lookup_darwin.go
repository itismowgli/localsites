package platform

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// LookupOutside makes this process ask macOS for names through a small tool instead of doing it itself.
//
// macOS's own lookup brings its network library into the process. With a VPN or network filter installed, that can
// set up a "flow director" (seen when the .test addresses moved away from Valet), and from then on every program we
// start gets stuck between fork and exec, using a whole processor core, and never runs. The tool gives the same
// answers as the browser gets: /etc/resolver, /etc/hosts, VPN and .local names.
func LookupOutside() {
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
		return &toolConn{}, nil
	}}
}

// toolConn is the "DNS server" Go's resolver talks to: one question in, one answer out. It is a net.PacketConn too,
// which tells Go to use the short format without lengths.
type toolConn struct {
	answer []byte
	until  time.Time
}

func (c *toolConn) Write(q []byte) (int, error) {
	var m dnsmessage.Message
	if err := m.Unpack(q); err != nil || len(m.Questions) != 1 {
		return 0, errors.New("unreadable question")
	}
	ask := m.Questions[0]
	r := dnsmessage.Message{Header: dnsmessage.Header{ID: m.ID, Response: true, RecursionDesired: true, RecursionAvailable: true}, Questions: m.Questions}
	ctx := context.Background()
	if !c.until.IsZero() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, c.until)
		defer cancel()
	}
	host := strings.ToLower(strings.TrimSuffix(ask.Name.String(), "."))
	addrs, err := []netip.Addr(nil), error(nil)
	if !searched(host) {
		addrs, err = askTool(ctx, host)
	}
	// nobody on the network says "no" to a .local name: silence until the limit is how macOS finds it missing too
	if err != nil && !(strings.HasSuffix(host, ".local") && errors.Is(err, os.ErrDeadlineExceeded)) {
		return 0, err
	}
	if len(addrs) == 0 && strings.Contains(host, ".") {
		missing.Store(host, true)
		time.AfterFunc(time.Second, func() { missing.Delete(host) })
	}
	if len(addrs) == 0 {
		r.RCode = dnsmessage.RCodeNameError
	}
	h := dnsmessage.ResourceHeader{Name: ask.Name, Type: ask.Type, Class: dnsmessage.ClassINET}
	for _, a := range addrs {
		switch {
		case ask.Type == dnsmessage.TypeA && a.Is4():
			r.Answers = append(r.Answers, dnsmessage.Resource{Header: h, Body: &dnsmessage.AResource{A: a.As4()}})
		case ask.Type == dnsmessage.TypeAAAA && a.Is6():
			r.Answers = append(r.Answers, dnsmessage.Resource{Header: h, Body: &dnsmessage.AAAAResource{AAAA: a.As16()}})
		}
	}
	c.answer, err = r.Pack()
	return len(q), err
}

func (c *toolConn) Read(b []byte) (int, error) {
	if c.answer == nil {
		return 0, io.EOF
	}
	n := copy(b, c.answer)
	c.answer = nil
	return n, nil
}

func (c *toolConn) ReadFrom(b []byte) (int, net.Addr, error) {
	n, err := c.Read(b)
	return n, c.RemoteAddr(), err
}
func (c *toolConn) WriteTo(b []byte, _ net.Addr) (int, error) { return c.Write(b) }
func (c *toolConn) Close() error                              { return nil }
func (c *toolConn) LocalAddr() net.Addr                       { return &net.UDPAddr{} }
func (c *toolConn) RemoteAddr() net.Addr                      { return &net.UDPAddr{} }
func (c *toolConn) SetDeadline(t time.Time) error             { c.until = t; return nil }
func (c *toolConn) SetReadDeadline(time.Time) error           { return nil }
func (c *toolConn) SetWriteDeadline(time.Time) error          { return nil }

// missing holds names found missing in the last second. Go then tries them again with this Mac's own domain added
// (often ".local", where each try waits 5 seconds); macOS already did its own search, so those are missing as well.
var missing sync.Map

func searched(host string) bool {
	for i, c := range host {
		if c == '.' {
			if _, ok := missing.Load(host[:i]); ok {
				return true
			}
		}
	}
	return false
}

func askTool(ctx context.Context, host string) ([]netip.Addr, error) {
	out, err := exec.CommandContext(ctx, "/usr/bin/dscacheutil", "-q", "host", "-a", "name", host).Output()
	if ctx.Err() != nil {
		return nil, os.ErrDeadlineExceeded
	}
	if err != nil {
		return nil, err
	}
	var addrs []netip.Addr
	for _, l := range strings.Split(string(out), "\n") {
		if k, v, ok := strings.Cut(l, ": "); ok && (k == "ip_address" || k == "ipv6_address") {
			for _, f := range strings.Fields(v) {
				if a, err := netip.ParseAddr(f); err == nil {
					addrs = append(addrs, a.WithZone("").Unmap())
				}
			}
		}
	}
	return addrs, nil
}
