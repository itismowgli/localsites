package daemon

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/localsites/localsites/internal/paths"
	"github.com/localsites/localsites/internal/version"
)

// The app must not keep using a service from an older LocalSites, and must leave a current one alone.
func TestEnsureCurrentReplacesAnOlderService(t *testing.T) {
	home, err := os.MkdirTemp("", "ls") // short: socket paths have a limit
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	t.Setenv("LOCALSITES_HOME", home)
	p := paths.Default()
	if !strings.HasPrefix(p.Run, home) {
		t.Fatalf("not a sandbox: %s", p.Run)
	}
	if err := p.Ensure(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.Run, "api.token"), []byte("t"), 0o600); err != nil {
		t.Fatal(err)
	}
	var quits atomic.Int32
	var serve func(ver string)
	serve = func(ver string) {
		_ = os.Remove(p.Socket("api"))
		l, err := net.Listen("unix", p.Socket("api"))
		if err != nil {
			t.Error(err)
			return
		}
		t.Cleanup(func() { _ = l.Close() })
		go func() {
			_ = http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// the real service holds any caller but the app at its gate for 90 seconds
				if c := r.Header.Get("X-LocalSites-Client"); c != "app" && !strings.HasSuffix(r.URL.Path, "/methods") {
					t.Errorf("%s was asked as %q, not as the app", r.URL.Path, c)
				}
				if strings.HasSuffix(r.URL.Path, "/quit") {
					quits.Add(1)
					_ = l.Close()
					serve(version.Version) // stands in for the service the app starts
				}
				_, _ = w.Write([]byte(`{"version":"` + ver + `"}`))
			}))
		}()
	}
	serve("0.1.0")
	// self is never needed here: the stand-in is up as soon as the old one is gone
	for range 2 { // the second call finds the current service and leaves it
		if _, err := EnsureCurrent(filepath.Join(home, "no-such-program")); err != nil {
			t.Fatal(err)
		}
		if n := quits.Load(); n != 1 {
			t.Fatalf("asked to quit %d times, want 1", n)
		}
	}
}
