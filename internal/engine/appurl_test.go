package engine

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestAppURLDiffers(t *testing.T) {
	for url, want := range map[string]bool{
		"http://shop.test":   true,
		"http://localhost":   true,
		"https://shop.test":  false,
		"https://shop.test/": false,
		"https://other.test": true,
	} {
		if got := appURLDiffers(url, "shop.test"); got != want {
			t.Errorf("appURLDiffers(%q) = %v, want %v", url, got, want)
		}
	}
}

func TestSetEnvValue(t *testing.T) {
	in := "# note\nAPP_NAME=Shop\nAPP_URL=\"http://localhost\"\nOTHER_APP_URL=x\nDB=1"
	out, ok := setEnvValue([]byte(in), "APP_URL", "https://shop.test")
	want := "# note\nAPP_NAME=Shop\nAPP_URL=\"https://shop.test\"\nOTHER_APP_URL=x\nDB=1"
	if !ok || string(out) != want {
		t.Fatalf("got %q (%v), want %q", out, ok, want)
	}
	if _, ok := setEnvValue([]byte("A=1\n"), "APP_URL", "x"); ok {
		t.Fatal("no APP_URL: nothing to change")
	}
	out, _ = setEnvValue([]byte("export APP_URL=http://a\r\nB=2\r\n"), "APP_URL", "https://s.test")
	if string(out) != "export APP_URL=https://s.test\r\nB=2\r\n" {
		t.Fatalf("got %q", out)
	}
}

func TestSocketRefused(t *testing.T) {
	dir, err := os.MkdirTemp("", "lsv")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "v.sock")
	if socketRefused(sock) {
		t.Fatal("no socket file: Valet isn't set up, not down")
	}
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Skip("unix sockets unavailable")
	}
	if socketRefused(sock) {
		t.Fatal("a listening socket is not down")
	}
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	l.Close() // the file stays, nobody listens: Valet's PHP-FPM stopped
	if !socketRefused(sock) {
		t.Fatal("a socket nobody listens on is down")
	}
}
