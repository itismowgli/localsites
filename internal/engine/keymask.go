package engine

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"html"
	"io"
	"net"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// A site with protected keys talks to the web server through keyMask: every protected value PHP sends out, in a
// page, a header or an error for the web server's log, becomes the same number of *. The same length, because the
// page's size was already announced. It covers how a value is normally shown (as it is, in JSON, HTML, an address,
// base64). Code written to get around it still can: it has to be able to use the key.

type keyMask struct {
	l     net.Listener
	mu    sync.RWMutex
	to    string
	forms [][]byte
	conns map[net.Conn]bool
}

// maskForms are the ways values are looked for.
func maskForms(values map[string]string) [][]byte {
	var out [][]byte
	seen := map[string]bool{}
	for _, v := range values {
		if len(v) < minSecretLen {
			continue // would also hide ordinary words
		}
		var j strings.Builder
		enc := json.NewEncoder(&j)
		enc.SetEscapeHTML(false) // as PHP writes it
		_ = enc.Encode(v)
		js := strings.Trim(strings.TrimSpace(j.String()), `"`)
		for _, f := range []string{v, js, strings.ReplaceAll(js, "/", `\/`), html.EscapeString(v), url.QueryEscape(v), url.PathEscape(v), base64.RawStdEncoding.EncodeToString([]byte(v))} {
			if !seen[f] {
				seen[f] = true
				out = append(out, []byte(f))
			}
		}
	}
	return out
}

// maskStream masks one stream that arrives in pieces. held is the end of the last piece that may be the start of a
// value; hidden marks what of it is already known to be masked (one value can begin inside another).
type maskStream struct {
	held   []byte
	hidden []bool
}

func (m *maskStream) next(piece []byte, forms [][]byte, last bool) []byte {
	buf := append(m.held, piece...)
	hide := append(m.hidden, make([]bool, len(piece))...)
	keep := 0
	for _, f := range forms { // look in the text as it was, so that masking one value doesn't hide the start of a longer one
		for at := 0; ; at++ {
			i := bytes.Index(buf[at:], f)
			if i < 0 {
				break
			}
			at += i
			for k := range f {
				hide[at+k] = true
			}
		}
		for n := min(len(f)-1, len(buf)); n > keep && !last; n-- {
			if bytes.HasSuffix(buf, f[:n]) {
				keep = n
			}
		}
	}
	out := buf[:len(buf)-keep]
	m.held, m.hidden = bytes.Clone(buf[len(out):]), slices.Clone(hide[len(out):])
	for i := range out {
		if hide[i] {
			out[i] = '*'
		}
	}
	return out
}

const (
	fcgiEnd    = 3
	fcgiStdout = 6
	fcgiStderr = 7
)

func writeRecord(w io.Writer, typ byte, id [2]byte, content []byte) error {
	for {
		n := min(len(content), 65535)
		h := []byte{1, typ, id[0], id[1], byte(n >> 8), byte(n), 0, 0}
		if _, err := w.Write(append(h, content[:n]...)); err != nil {
			return err
		}
		if content = content[n:]; len(content) == 0 {
			return nil
		}
	}
}

// maskFCGI copies PHP's answers from r to w, masked.
func maskFCGI(w io.Writer, in io.Reader, forms [][]byte) error {
	r := bufio.NewReaderSize(in, 32<<10)
	streams := map[byte]*maskStream{fcgiStdout: {}, fcgiStderr: {}}
	var h [8]byte
	for {
		if _, err := io.ReadFull(r, h[:]); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		typ, id, n := h[1], [2]byte{h[2], h[3]}, int(binary.BigEndian.Uint16(h[4:6]))
		body := make([]byte, n+int(h[6]))
		if _, err := io.ReadFull(r, body); err != nil {
			return err
		}
		body = body[:n]
		if s := streams[typ]; s != nil && n > 0 {
			if out := s.next(body, forms, false); len(out) > 0 {
				if err := writeRecord(w, typ, id, out); err != nil {
					return err
				}
			}
			continue
		}
		for t, s := range streams { // the end of one stream, or of the request: what was held back goes out first
			if t == typ || typ == fcgiEnd {
				if len(s.held) > 0 {
					if err := writeRecord(w, t, id, s.next(nil, forms, true)); err != nil {
						return err
					}
				}
			}
		}
		if err := writeRecord(w, typ, id, body); err != nil {
			return err
		}
	}
}

func (m *keyMask) serve() {
	for {
		c, err := m.l.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil { // for example too many open files: the site must come back by itself
			time.Sleep(50 * time.Millisecond)
			continue
		}
		go m.handle(c)
	}
}

func (m *keyMask) track(c net.Conn, on bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if on {
		m.conns[c] = true
	} else {
		delete(m.conns, c)
	}
}

func (m *keyMask) handle(c net.Conn) {
	defer c.Close()
	m.mu.RLock()
	to, forms := m.to, m.forms
	m.mu.RUnlock()
	php, err := net.Dial("unix", to)
	if err != nil {
		return // the web server answers 503, as when PHP is down
	}
	defer php.Close()
	m.track(c, true)
	defer m.track(c, false)
	go func() { // the web server went away: stop PHP's side too
		_, _ = io.Copy(php, c)
		_ = php.Close()
	}()
	_ = maskFCGI(c, php, forms)
}

func (m *keyMask) close() {
	_ = m.l.Close() // also removes the socket file
	m.mu.Lock()
	defer m.mu.Unlock()
	for c := range m.conns {
		_ = c.Close()
	}
}

// maskWant: PHP's own socket behind the one the web server uses, and the values to mask.
type maskWant struct {
	to     string
	values map[string]string
}

// closeMasks frees the sockets that are not in want. Before PHP starts: it may listen there itself next.
func (e *Engine) closeMasks(want map[string]maskWant) {
	e.maskMu.Lock()
	defer e.maskMu.Unlock()
	for sock, m := range e.masks {
		if _, ok := want[sock]; !ok || !exists(sock) {
			m.close()
			delete(e.masks, sock)
		}
	}
}

// openMasks listens on the sockets in want. After PHP has restarted: a stopping PHP deletes the socket it had.
func (e *Engine) openMasks(want map[string]maskWant) error {
	e.closeMasks(want)
	e.maskMu.Lock()
	defer e.maskMu.Unlock()
	var errs error
	for sock, w := range want {
		forms := maskForms(w.values)
		if m := e.masks[sock]; m != nil {
			m.mu.Lock()
			m.to, m.forms = w.to, forms
			m.mu.Unlock()
			continue
		}
		_ = os.Remove(sock) // PHP's own, from before the project had protected keys
		l, err := net.Listen("unix", sock)
		if err == nil {
			err = os.Chmod(sock, 0o600)
		}
		if err != nil {
			errs = errors.Join(errs, err)
			continue
		}
		m := &keyMask{l: l, to: w.to, forms: forms, conns: map[net.Conn]bool{}}
		if e.masks == nil {
			e.masks = map[string]*keyMask{}
		}
		e.masks[sock] = m
		go m.serve()
	}
	return errs
}

// phpSocks: PHP's own socket for a project, and the one the web server uses when that is another.
func (e *Engine) phpSocks(folder string) []string {
	sock := e.fpmSock(folder)
	e.maskMu.Lock()
	defer e.maskMu.Unlock()
	if m := e.masks[sock]; m != nil {
		m.mu.RLock()
		defer m.mu.RUnlock()
		return []string{m.to, sock}
	}
	return []string{sock}
}
