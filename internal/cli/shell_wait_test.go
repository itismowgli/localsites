package cli

import (
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/localsites/localsites/internal/paths"
)

// A service that takes the connection and never answers must not hold "php" up.
func TestPHPNeverWaitsForASilentService(t *testing.T) {
	home, err := os.MkdirTemp("/tmp", "lst") // short: unix socket paths are limited
	if err != nil {
		t.Skip(err)
	}
	defer os.RemoveAll(home)
	t.Setenv("LOCALSITES_HOME", home)
	p := paths.Default()
	os.MkdirAll(filepath.Dir(p.Socket("api")), 0o700)
	ln, err := net.Listen("unix", p.Socket("api"))
	if err != nil {
		t.Skip(err)
	}
	defer ln.Close()
	os.WriteFile(filepath.Join(p.Run, "api.token"), []byte("t"), 0o600)
	serviceWait = 50 * time.Millisecond
	defer func() { serviceWait = 2 * time.Second }()
	start := time.Now()
	if _, bin, _, _, err := phpFromService("."); err == nil || bin != "" || time.Since(start) > time.Second {
		t.Fatalf("%q %v after %v", bin, err, time.Since(start))
	}
}
