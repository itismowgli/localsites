//go:build e2e

package e2e

import (
	"bytes"
	"crypto/md5"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/localsites/localsites/internal/engine"
	lsruntime "github.com/localsites/localsites/internal/runtime"
)

// A protected key reaches the site, and nobody else: not .env, another site, a file, the process list or a log.
func TestProtectedKeys(t *testing.T) {
	ev := setup(t)
	key := strings.Join([]string{"sk", "FAKE", "e2e", "0123456789"}, "_") // joined, so this file doesn't hold it either
	page := `<?php $k = getenv("STRIPE_SECRET"); echo "[" . ($k ? md5($k) : "") . "|" . (($_SERVER["STRIPE_SECRET"] ?? "") === (string) $k ? "same" : "differs") . "]";
if (isset($_GET["log"])) error_log("key $k");
if (isset($_GET["show"])) { header("X-Key: $k"); header("Content-Length: " . (strlen(json_encode(["k" => $k])) + 300000)); ob_clean(); echo json_encode(["k" => $k]), str_repeat("z", 300000); }
if (isset($_GET["info"])) phpinfo();
if ($_SERVER["REQUEST_METHOD"] === "POST") echo md5(file_get_contents("php://input"));`
	fp := func(k string) string { return fmt.Sprintf("[%x|same]", md5.Sum([]byte(k))) }
	env := filepath.Join(ev.sites, "hello", ".env")
	const other = "APP_NAME=shop\n"
	write(t, filepath.Join(ev.sites, "hello", "index.php"), page)
	write(t, filepath.Join(ev.sites, "pubapp", "public", "index.php"), page)
	write(t, env, other+"STRIPE_SECRET="+key+"\n")
	ev.set("hello", engine.SitePatch{Enabled: on()})
	ev.set("pubapp", engine.SitePatch{Enabled: on()})
	want := fp(key)
	if _, body := ev.get("https://hello.test/"); body != "[|same]" {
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
	if _, body := ev.get("https://pubapp.test/"); body != "[|same]" {
		t.Fatalf("another site got %q", body)
	}
	masked := func(server string) {
		t.Helper()
		stars := `{"k":"` + strings.Repeat("*", len(key)) + `"}`
		res, err := ev.client.Get("https://hello.test/?show=1")
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || string(b) != stars+strings.Repeat("z", 300000) || strings.Contains(fmt.Sprint(res.Header), key) || res.Header.Get("X-Key") == "" {
			t.Fatalf("%s: the page shows %.80q, %d bytes, header %q, %v", server, b, len(b), res.Header.Get("X-Key"), err)
		}
		if _, body := ev.get("https://hello.test/?info=1"); strings.Contains(body, key) || !strings.Contains(body, "STRIPE_SECRET") {
			t.Fatalf("%s: phpinfo shows the key", server)
		}
		up := bytes.Repeat([]byte("upload "), 200000)
		res, err = ev.client.Post("https://hello.test/", "application/octet-stream", bytes.NewReader(up))
		if err != nil {
			t.Fatal(err)
		}
		b, _ = io.ReadAll(res.Body)
		res.Body.Close()
		if string(b) != want+fmt.Sprintf("%x", md5.Sum(up)) {
			t.Fatalf("%s: upload: %d %.100q", server, res.StatusCode, b)
		}
		var wg sync.WaitGroup
		for range 100 {
			wg.Go(func() {
				res, err := ev.client.Get("https://hello.test/")
				if err != nil {
					t.Error(err)
					return
				}
				defer res.Body.Close()
				if b, _ := io.ReadAll(res.Body); string(b) != want {
					t.Errorf("%s: one of many got %d %.60q", server, res.StatusCode, b)
				}
			})
		}
		wg.Wait()
	}
	masked("apache")
	if _, _, _, ok := lsruntime.Nginx(); ok {
		nginx, apache := "nginx", "apache"
		ev.set("hello", engine.SitePatch{Server: &nginx})
		masked("nginx")
		ev.set("hello", engine.SitePatch{Server: &apache})
	}
	ev.set("hello", engine.SitePatch{Enabled: off()})
	ev.set("hello", engine.SitePatch{Enabled: on()})
	if _, body := ev.get("https://hello.test/"); body != want {
		t.Fatalf("after off and on: %q", body)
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
	if _, body := ev.get("https://hello.test/"); body != fp(key+"new") {
		t.Fatalf("after replacing: %q", body)
	}
	if _, err := ev.e.UnprotectEnv("hello", nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(env); string(b) != other+"STRIPE_SECRET="+key+"new\n" {
		t.Fatalf(".env put back: %q", b)
	}
	if _, body := ev.get("https://hello.test/"); body != "[|same]" {
		t.Fatalf("PHP still has it: %q", body)
	}
}

// PHP refuses its new settings: it runs on as it was, so the site must keep the connection it has.
func TestSiteAnswersWhenPHPRefusesSettings(t *testing.T) {
	ev := setup(t)
	const key = "FAKE_e2e_9876543210"
	write(t, filepath.Join(ev.sites, "hello", "index.php"), `<?php $k = (string) getenv("STRIPE_SECRET"); echo strlen($k), "[", $k, "]";`)
	write(t, filepath.Join(ev.sites, "hello", ".env"), "STRIPE_SECRET="+key+"\n")
	ev.set("hello", engine.SitePatch{Enabled: on()})
	confs, err := filepath.Glob(filepath.Join(ev.home, "generated", "php-fpm-*.conf"))
	if err != nil || len(confs) == 0 {
		t.Fatal(confs, err)
	}
	refuse := func(yes bool) {
		mode := os.FileMode(0o600)
		if yes {
			mode = 0o400
		}
		for _, c := range confs {
			if err := os.Chmod(c, mode); err != nil {
				t.Fatal(err)
			}
		}
	}
	answers := func(when, want string) {
		t.Helper()
		if code, body := ev.get("https://hello.test/"); code != 200 || body != want {
			t.Fatalf("%s: %d %q, want %q", when, code, body, want)
		}
	}
	none, masked := "0[]", fmt.Sprintf("%d[%s]", len(key), strings.Repeat("*", len(key)))
	refuse(true)
	log, err := ev.e.ProtectEnv("hello", []string{"STRIPE_SECRET"}, false)
	if err == nil && !strings.Contains(strings.Join(log, "\n"), "still runs with the keys it had") {
		t.Errorf("doesn't say that PHP refused: %q", log)
	}
	answers("first key protected", none)
	refuse(false)
	ev.e.Apply()
	if err != nil { // it said no, so nothing was protected
		if log, err = ev.e.ProtectEnv("hello", []string{"STRIPE_SECRET"}, false); err != nil || len(log) != 1 {
			t.Fatal(log, err)
		}
	}
	answers("PHP takes settings again", masked)
	refuse(true)
	_, err = ev.e.UnprotectEnv("hello", nil)
	t.Log("put back:", err)
	answers("last key put back", masked)
	refuse(false)
	if _, err := ev.e.UnprotectEnv("hello", nil); err != nil {
		t.Log("put back again:", err)
	}
	ev.e.Apply()
	answers("at the end", none)
}
