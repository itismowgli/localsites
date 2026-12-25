package engine

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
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

// phpHTML are PHP's own spellings of quotes; Go's html package writes others.
var phpHTML = []*strings.Replacer{
	strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;"),
	strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#039;"),
	strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;"),
}

// phpJSON writes other letters as \uXXXX, as json_encode does unless told not to.
func phpJSON(js string) string {
	var b strings.Builder
	for _, r := range js {
		switch {
		case r < 0x80:
			b.WriteRune(r)
		case r > 0xffff:
			hi, lo := utf16.EncodeRune(r)
			fmt.Fprintf(&b, `\u%04x\u%04x`, hi, lo)
		default:
			fmt.Fprintf(&b, `\u%04x`, r)
		}
	}
	return b.String()
}

// hexJSON is what JSON_HEX_TAG and its relatives add (Laravel's @json and Js::from use them).
var hexJSON = strings.NewReplacer(`\"`, `\u0022`, "'", `\u0027`, "&", `\u0026`, "<", `\u003C`, ">", `\u003E`)

// ordinaryWord: too short, or a word like "password" or "localhost". Masking it would break pages: a login form has
// type="password" in it.
func ordinaryWord(v string) bool {
	return len(v) < minSecretLen || len(v) < 16 && strings.Trim(v, "abcdefghijklmnopqrstuvwxyz") == ""
}

// maskForms are the ways values are looked for.
func maskForms(values map[string]string) [][]byte {
	var out [][]byte
	seen := map[string]bool{}
	for _, v := range values {
		if ordinaryWord(v) {
			continue
		}
		var j strings.Builder
		enc := json.NewEncoder(&j)
		enc.SetEscapeHTML(false) // as PHP writes it
		_ = enc.Encode(v)
		js := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(j.String()), `"`), `"`)
		query := url.QueryEscape(v)
		all := []string{v, html.EscapeString(v), query, strings.ReplaceAll(query, "~", "%7E"), strings.ReplaceAll(query, "+", "%20"), url.PathEscape(v), base64.RawStdEncoding.EncodeToString([]byte(v))}
		for _, h := range phpHTML {
			all = append(all, h.Replace(v))
		}
		for _, s := range []string{js, phpJSON(js), hexJSON.Replace(js), hexJSON.Replace(phpJSON(js))} {
			all = append(all, s, strings.ReplaceAll(s, "/", `\/`))
		}
		for _, f := range all {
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

// track adds a connection; false when the mask has closed meanwhile.
func (m *keyMask) track(c net.Conn) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.conns == nil {
		return false
	}
	m.conns[c] = true
	return true
}

func (m *keyMask) untrack(c net.Conn) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.conns, c)
}

func (m *keyMask) handle(c net.Conn) {
	defer c.Close()
	if !m.track(c) {
		return
	}
	defer m.untrack(c)
	m.mu.RLock()
	to, forms := m.to, m.forms
	m.mu.RUnlock()
	php, err := net.Dial("unix", to)
	if err != nil {
		return // the web server answers 503, as when PHP is down
	}
	defer php.Close()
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
	m.conns = nil
}

// maskWant: PHP's own socket behind the one the web server uses, and the values to mask.
type maskWant struct {
	keep   bool // leave this socket as it is: PHP didn't take its new settings
	to     string
	values map[string]string
}

// closeMasks frees the sockets that are not in want. Before PHP starts: it may listen there itself next.
func (e *Engine) closeMasks(want map[string]maskWant) {
	e.maskMu.Lock()
	defer e.maskMu.Unlock()
	for sock, m := range e.masks {
		if w, ok := want[sock]; !w.keep && (!ok || !exists(sock)) {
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
		if w.keep {
			continue
		}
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
			if err = os.Chmod(sock, 0o600); err != nil {
				_ = l.Close()
			}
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
