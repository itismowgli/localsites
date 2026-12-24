//go:build e2e

package e2e

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/localsites/localsites/internal/engine"
)

// A protected key reaches the site, and nobody else: not .env, another site, a file, the process list or a log.
func TestProtectedKeys(t *testing.T) {
	ev := setup(t)
	key := strings.Join([]string{"sk", "FAKE", "e2e", "0123456789"}, "_") // joined, so this file doesn't hold it either
	page := `<?php echo "[" . getenv("STRIPE_SECRET") . "|" . ($_SERVER["STRIPE_SECRET"] ?? "") . "]"; if (isset($_GET["log"])) error_log("key " . getenv("STRIPE_SECRET"));`
	env := filepath.Join(ev.sites, "hello", ".env")
	const other = "APP_NAME=shop\n"
	write(t, filepath.Join(ev.sites, "hello", "index.php"), page)
	write(t, filepath.Join(ev.sites, "pubapp", "public", "index.php"), page)
	write(t, env, other+"STRIPE_SECRET="+key+"\n")
	ev.set("hello", engine.SitePatch{Enabled: on()})
	ev.set("pubapp", engine.SitePatch{Enabled: on()})
	want := "[" + key + "|" + key + "]"
	if _, body := ev.get("https://hello.test/"); body != "[|]" {
		t.Fatalf("before: %q", body)
	}
	if _, err := ev.e.ProtectEnv("hello", []string{"STRIPE_SECRET"}, false); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(env); string(b) != other+"STRIPE_SECRET=\n" {
		t.Fatalf(".env after: %q", b)
	}
	if _, body := ev.get("https://hello.test/?log=1"); body != want {
		t.Fatalf("the site got %q", body)
	}
	if _, body := ev.get("https://pubapp.test/"); body != "[|]" {
		t.Fatalf("another site got %q", body)
	}
	out, err := exec.Command("ps", "axeww").Output()
	if err != nil || bytes.Contains(out, []byte(key)) {
		t.Fatalf("the process list shows the key (%v)", err)
	}
	_ = filepath.WalkDir(ev.home, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() || filepath.Base(p) == "secrets.json" || strings.HasSuffix(p, "-php.log") { // the test's own store; the site's own code wrote the log
			return nil
		}
		if b, _ := os.ReadFile(p); bytes.Contains(b, []byte(key)) {
			t.Errorf("%s holds the key", p)
		}
		return nil
	})
	if log, err := ev.e.Log("site-php", "hello", 50); err != nil || strings.Contains(log, key) || !strings.Contains(log, "[secret STRIPE_SECRET]") {
		t.Errorf("log shown to agents: %q %v", log, err)
	}
	ev.set("pubapp", engine.SitePatch{Enabled: off()}) // another project's change must not lose the key
	if _, body := ev.get("https://hello.test/"); body != want {
		t.Fatalf("after another project changed: %q", body)
	}
	if _, err := ev.e.ReplaceEnvKey("hello", "STRIPE_SECRET", key+"new"); err != nil {
		t.Fatal(err)
	}
	if _, body := ev.get("https://hello.test/"); !strings.Contains(body, key+"new") {
		t.Fatalf("after replacing: %q", body)
	}
	if _, err := ev.e.UnprotectEnv("hello", nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(env); string(b) != other+"STRIPE_SECRET="+key+"new\n" {
		t.Fatalf(".env put back: %q", b)
	}
	if _, body := ev.get("https://hello.test/"); body != "[|]" {
		t.Fatalf("PHP still has it: %q", body)
	}
}
