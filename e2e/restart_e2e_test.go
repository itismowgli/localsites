//go:build e2e

package e2e

import (
	"strings"
	"testing"

	"github.com/localsites/localsites/internal/engine"
)

// services.restart touches only the service it names.
func TestRestartOneService(t *testing.T) {
	ev := setup(t)
	ev.set("hello", engine.SitePatch{Enabled: on(), PHP: str("8.5")})
	if code, body := ev.get("https://hello.test/"); code != 200 || !strings.Contains(body, "php=8.5") {
		t.Fatalf("before: %d %s", code, body)
	}
	pid := func(name string) int { return ev.e.Sup.Status(name).PID }
	apache, fpm := pid("apache"), pid("php-8.5")
	if apache == 0 || fpm == 0 {
		t.Fatalf("expected both running: apache=%d fpm=%d", apache, fpm)
	}
	if _, err := ev.e.RestartService("php-8.5"); err != nil {
		t.Fatal(err)
	}
	if pid("php-8.5") == 0 || pid("php-8.5") == fpm {
		t.Fatalf("php-8.5 should be a new process: %d -> %d", fpm, pid("php-8.5"))
	}
	if pid("apache") != apache {
		t.Fatal("restarting PHP must not restart Apache")
	}
	fpm = pid("php-8.5")
	if _, err := ev.e.RestartService("apache"); err != nil {
		t.Fatal(err)
	}
	if pid("apache") == 0 || pid("apache") == apache || pid("php-8.5") != fpm {
		t.Fatalf("apache restart: apache %d -> %d, php %d -> %d", apache, pid("apache"), fpm, pid("php-8.5"))
	}
	if code, body := ev.get("https://hello.test/"); code != 200 || !strings.Contains(body, "php=8.5") {
		t.Fatalf("after: %d %s", code, body)
	}
	for _, bad := range []string{"", "php-1.0", "../x", "bogus"} {
		if _, err := ev.e.RestartService(bad); err == nil {
			t.Errorf("%q should be refused", bad)
		}
	}
}
