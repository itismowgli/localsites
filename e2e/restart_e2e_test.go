//go:build e2e

package e2e

import (
	"strings"
	"testing"
	"time"

	"github.com/localsites/localsites/internal/engine"
	"github.com/localsites/localsites/internal/proc"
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

// services.stop stops only the service it names; RestartService brings it back.
func TestStopOneService(t *testing.T) {
	ev := setup(t)
	ev.set("hello", engine.SitePatch{Enabled: on(), PHP: str("8.5")})
	pid := func(name string) int { return ev.e.Sup.Status(name).PID }
	apache := pid("apache")
	if apache == 0 || pid("php-8.5") == 0 {
		t.Fatal("expected both running")
	}
	if log, err := ev.e.StopService("php-8.5"); err != nil || len(log) != 1 || log[0] != "Stopped PHP 8.5" {
		t.Fatalf("stop: %v %v", log, err)
	}
	if pid("php-8.5") != 0 || pid("apache") != apache {
		t.Fatalf("only php-8.5 should stop: php=%d apache=%d (was %d)", pid("php-8.5"), pid("apache"), apache)
	}
	if log, err := ev.e.StopService("php-8.5"); err != nil || len(log) != 1 || log[0] != "PHP 8.5 is not running" {
		t.Fatalf("second stop: %v %v", log, err)
	}
	if _, err := ev.e.RestartService("php-8.5"); err != nil {
		t.Fatal(err)
	}
	if pid("php-8.5") == 0 {
		t.Fatal("restart should bring php-8.5 back")
	}
	if code, body := ev.get("https://hello.test/"); code != 200 || !strings.Contains(body, "php=8.5") {
		t.Fatalf("after: %d %s", code, body)
	}
	for _, bad := range []string{"", "php-1.0", "../x", "bogus"} {
		if _, err := ev.e.StopService(bad); err == nil {
			t.Errorf("%q should be refused", bad)
		}
	}
}

// Apache with a recent OpenSSL crashes on its 125th reload; LocalSites reloads it on every change.
func TestApacheSurvivesManyReloads(t *testing.T) {
	ev := setup(t)
	ev.set("hello", engine.SitePatch{Enabled: on(), PHP: str("8.5")})
	for i := range 140 {
		if err := ev.e.Sup.Signal("apache", proc.SigReloadApache); err != nil {
			t.Fatalf("reload %d: %v", i+1, err)
		}
		time.Sleep(80 * time.Millisecond)
		if st := ev.e.Sup.Status("apache"); !st.Running || st.Restarts > 0 {
			t.Fatalf("Apache crashed on reload %d: %+v", i+1, st)
		}
	}
	time.Sleep(time.Second)
	if code, body := ev.get("https://hello.test/"); code != 200 || !strings.Contains(body, "php=8.5") {
		t.Fatalf("after: %d %s", code, body)
	}
}
