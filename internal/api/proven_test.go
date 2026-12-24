package api

import (
	"io"
	"net"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/localsites/localsites/internal/paths"
)

// A program that took the service's socket gets nothing of a request that carries a key.
func TestSecretsOnlyGoToTheRealService(t *testing.T) {
	dir := "/tmp" // a socket's path must be short, and the Mac's own temp folder isn't
	if runtime.GOOS == "windows" {
		dir = ""
	}
	home, err := os.MkdirTemp(dir, "lsp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("LOCALSITES_HOME", home)
	p := paths.Default()
	if err := p.Ensure(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tokenPath(p), []byte("tok"), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", socketPath(p))
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan string, 20)
	go func() {
		_ = http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			got <- r.URL.Path + " " + string(b)
			_, _ = w.Write([]byte("{}"))
		}))
	}()
	t.Cleanup(func() { l.Close() })
	c, err := Dial(p)
	if err != nil {
		t.Fatal(err)
	}
	<-got // Dial's own harmless request
	real, provable := serviceIsSelf, serviceProvable
	t.Cleanup(func() { serviceIsSelf, serviceProvable = real, provable })
	serviceProvable = func() bool { return true }

	serviceIsSelf = func(net.Conn) bool { return false }
	for _, m := range carrySecrets {
		if _, ok := FindMethod(m); !ok {
			t.Errorf("%s is not a method", m)
		}
		if _, err := c.Call(m, map[string]string{"key": "s3cret"}); err == nil || !strings.Contains(err.Error(), "nothing was sent") || strings.Contains(err.Error(), "may or may not") {
			t.Errorf("%s: %v", m, err)
		}
	}
	select {
	case r := <-got:
		t.Fatalf("the other program was sent %q", r)
	case <-time.After(50 * time.Millisecond):
	}
	for _, m := range carrySecrets {
		if slices.Contains(repeatable, m) {
			t.Errorf("%s would be sent twice", m)
		}
	}
	serviceIsSelf = func(net.Conn) bool { return true }
	if _, err := c.Call("secrets.unlock", map[string]string{"key": "s3cret"}); err != nil {
		t.Fatal(err)
	}
	if r := <-got; !strings.Contains(r, "s3cret") {
		t.Fatalf("the real service got %q", r)
	}
}
