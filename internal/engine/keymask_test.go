//go:build !windows

package engine

import (
	"bytes"
	"math/rand/v2"
	"strings"
	"testing"
)

// Every value is masked however the stream is cut up, nothing else changes, and the length stays.
func TestMaskStream(t *testing.T) {
	forms := maskForms(map[string]string{"A": "sk_live_abcdefgh", "B": "sk_live_abcdefghLONGER", "C": `we"ird/&key value`, "SHORT": "root", "R": "aaaaaaab"})
	in := `x sk_live_abcdefgh y sk_live_abcdefghLONGER sk_live_abcdefghLONG {"k":"we\"ird\/&key value"} we&#34;ird/&amp;key value root aaaaaaaaaaaaaab c2tfbGl2ZV9hYmNkZWZnaA== sk_live_`
	want := (&maskStream{}).next([]byte(in), forms, true)
	if len(want) != len(in) || bytes.Contains(want, []byte("sk_live_a")) || bytes.Contains(want, []byte("LONGER")) || bytes.Contains(want, []byte("ird")) || bytes.Contains(want, []byte("c2tf")) ||
		!bytes.Contains(want, []byte("root")) || !bytes.HasSuffix(want, []byte(" sk_live_")) || !bytes.HasPrefix(want, []byte("x ****************"+" y")) {
		t.Fatalf("%s", want)
	}
	for range 3000 {
		m, out, rest := &maskStream{}, []byte{}, []byte(in)
		for len(rest) > 0 {
			n := 1 + rand.IntN(min(len(rest), 40))
			out = append(out, m.next(bytes.Clone(rest[:n]), forms, false)...)
			rest = rest[n:]
		}
		if out = append(out, m.next(nil, forms, true)...); !bytes.Equal(out, want) {
			t.Fatalf("cut up differently:\n%s\n%s", out, want)
		}
	}
}

// How PHP 7.4 to 8.5 write one awkward value: copied from their output.
func TestMaskPHPSpellings(t *testing.T) {
	forms := maskForms(map[string]string{"K": `ab"c'd&<é😀/ ~z"`})
	for _, s := range []string{
		`ab\"c'd&<\u00e9\ud83d\ude00\/ ~z\"`, `ab\"c'd&<\u00e9\ud83d\ude00/ ~z\"`, `ab\"c'd&<é😀\/ ~z\"`,
		`ab\u0022c\u0027d\u0026\u003C\u00e9\ud83d\ude00\/ ~z\u0022`,
		`ab&quot;c'd&amp;&lt;é😀/ ~z&quot;`, `ab&quot;c&#039;d&amp;&lt;é😀/ ~z&quot;`, `ab&quot;c&apos;d&amp;&lt;é😀/ ~z&quot;`,
		`ab%22c%27d%26%3C%C3%A9%F0%9F%98%80%2F+%7Ez%22`, `ab%22c%27d%26%3C%C3%A9%F0%9F%98%80%2F%20~z%22`,
	} {
		if got := string((&maskStream{}).next([]byte("<"+s+">"), forms, true)); got != "<"+strings.Repeat("*", len(s))+">" {
			t.Errorf("%s came out as %s", s, got)
		}
	}
}

func TestMaskLeavesOrdinaryWords(t *testing.T) {
	const page = `<input type="password" name="password"> localhost`
	forms := maskForms(map[string]string{"MAIL_PASSWORD": "password", "HOST_KEY": "localhost", "LONG": "correcthorsebattery"})
	if got := string((&maskStream{}).next([]byte(page+" correcthorsebattery"), forms, true)); got != page+" *******************" {
		t.Errorf("%s", got)
	}
}

func TestMaskFCGI(t *testing.T) {
	forms := maskForms(map[string]string{"A": "sk_live_abcdefgh"})
	var in, out bytes.Buffer
	id := [2]byte{0, 1}
	big := strings.Repeat("z", 65530)
	_ = writeRecord(&in, fcgiStdout, id, []byte("Status: 200\r\n\r\nsk_live_"))
	_ = writeRecord(&in, fcgiStderr, id, []byte("err sk_live_abcdefgh"))
	_ = writeRecord(&in, fcgiStdout, id, []byte("abcdefgh "+big+" sk_li")) // a value across records, and one that never ends
	_ = writeRecord(&in, fcgiStdout, id, nil)
	_ = writeRecord(&in, fcgiEnd, id, make([]byte, 8))
	if err := maskFCGI(&out, &in, forms); err != nil {
		t.Fatal(err)
	}
	got := map[byte]string{}
	last := byte(0)
	for b := out.Bytes(); len(b) > 0; {
		n := int(b[4])<<8 | int(b[5])
		got[b[1]] += string(b[8 : 8+n])
		last, b = b[1], b[8+n:]
	}
	if got[fcgiStdout] != "Status: 200\r\n\r\n**************** "+big+" sk_li" || got[fcgiStderr] != "err ****************" || last != fcgiEnd {
		t.Errorf("stdout %.60q stderr %q last %d", got[fcgiStdout], got[fcgiStderr], last)
	}
}
