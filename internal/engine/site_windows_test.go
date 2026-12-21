package engine

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/localsites/localsites/internal/config"
	"github.com/localsites/localsites/internal/programs"
	"github.com/localsites/localsites/internal/runtime"
)

// TestRealSites serves PHP projects over HTTPS with the programs TestRealPrograms installed.
func TestRealSites(t *testing.T) {
	if os.Getenv("LOCALSITES_TEST_PROGRAMS") != "1" {
		t.Skip("set LOCALSITES_TEST_PROGRAMS=1 to download the real programs")
	}
	if _, _, _, ok := runtime.Apache(); !ok {
		t.Fatal("Apache isn't installed: run TestRealPrograms first")
	}
	older := []string{"7.4", "8.0", "8.1", "8.2", "8.3"} // only a project that uses one asks for it
	for _, v := range older {
		if _, ok := runtime.FindPHP(v); ok {
			continue
		}
		for _, p := range programs.Catalog {
			if p.ID == "php@"+v {
				if err := programs.Install(context.Background(), p); err != nil {
					t.Fatalf("PHP %s: %v", v, err)
				}
			}
		}
	}
	root := filepath.Join(t.TempDir(), "my sites") // with a space, as in C:\Users\First Last
	write := func(name, text string) {
		file := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("hello/index.php", `<?php echo "php=" . PHP_MAJOR_VERSION . "." . PHP_MINOR_VERSION . " via=" . ($_GET["via"] ?? "direct");`)
	write("hello/.htaccess", "RewriteEngine On\nRewriteRule ^pretty$ index.php?via=rewrite [L]\nRewriteCond %{REQUEST_FILENAME} !-f\nRewriteRule ^app/ front.php [L]\n")
	write("hello/front.php", `<?php echo implode(" ", [$_SERVER["REQUEST_URI"], $_SERVER["SCRIPT_NAME"], $_SERVER["PHP_SELF"], basename($_SERVER["SCRIPT_FILENAME"]), $_SERVER["HTTPS"] ?? "no", $_SERVER["REMOTE_ADDR"], $_SERVER["HTTP_HOST"]]);`)
	write("hello/.env", "SECRET=never-served\n")
	write("hello/.git/config", "never-served\n")
	write("hello/post.php", `<?php echo $_POST["name"] . " " . strlen($_POST["big"]);`)
	write("hello/slow.php", `<?php sleep(12); echo "done";`)
	write("hello/ext.php", `<?php echo implode(" ", array_filter(["curl","fileinfo","gd","intl","mbstring","mysqli","openssl","pdo_mysql","pdo_sqlite","zip"], fn($e) => !extension_loaded($e))), "|", ini_get("memory_limit"), "|", php_ini_loaded_file();`)
	write("hello/env.php", `<?php echo "[", getenv("LS_TEST_PRIVATE"), getenv("LOCALSITES_HOME"), "] ", getenv("SystemRoot") ? "ok" : "no SystemRoot";`)
	t.Setenv("LS_TEST_PRIVATE", "only for the service")
	write("broken/index.php", `<?php throw new Exception("boom");`)
	write("old/public/index.php", `<?php echo "php=" . PHP_MAJOR_VERSION . "." . PHP_MINOR_VERSION . " " . ini_get("memory_limit");`)
	write("old/secret.txt", "outside the web root")

	e, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Store.Update(func(c *config.Config) error {
		c.Settings.SitesRoot, c.Settings.Roots, c.Settings.FrontDoor = root, []config.Root{{Path: root, Label: "test"}}, "builtin"
		c.Settings.HTTPPort, c.Settings.HTTPSPort, c.Settings.DNSPort = 18080, 18443, 15354 // 80 is taken on GitHub's machines
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if e, err = New(); err != nil {
		t.Fatal(err)
	}
	defer e.StopAll()
	on, v85, v74 := true, "8.5", "7.4"
	ini := map[string]string{"memory_limit": "300M"}
	sites := map[string]SitePatch{"hello": {Enabled: &on, PHP: &v85}, "broken": {Enabled: &on, PHP: &v85}, "old": {Enabled: &on, PHP: &v74, PHPIni: &ini}}
	for _, v := range older[1:] { // every other offered version serves a page with the usual extensions
		v := v
		folder := "php" + strings.ReplaceAll(v, ".", "")
		write(folder+"/index.php", `<?php echo PHP_MAJOR_VERSION . "." . PHP_MINOR_VERSION, " ", implode(",", array_filter(["curl","mbstring","mysqli","openssl","pdo_mysql","intl","gd","zip"], fn($e) => !extension_loaded($e)));`)
		sites[folder] = SitePatch{Enabled: &on, PHP: &v}
	}
	for folder, p := range sites {
		if err := e.UpdateSite(folder, p); err != nil {
			t.Fatalf("%s: %v", folder, err)
		}
	}
	for _, l := range e.Apply() {
		t.Log("apply: ", l)
	}
	client := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: e.CA.Pool()}, // only our certificate counts
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", fmt.Sprintf("127.0.0.1:%d", e.Store.Get().Settings.HTTPSPort))
		},
	}}
	read := func(r *http.Response, err error) (int, string) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return r.StatusCode, string(b)
	}
	get := func(url string) (int, string) { t.Helper(); return read(client.Get(url)) }
	for url, want := range map[string]string{
		"https://hello.test/":                  "php=8.5 via=direct",
		"https://hello.test/pretty":            "php=8.5 via=rewrite",
		"https://hello.test/app/users?page=2":  "/app/users?page=2 /front.php /front.php front.php on 127.0.0.1 hello.test",
		"https://old.test/":                    "php=7.4 300M",
		"https://hello.test/front.php?a=b&c=d": "/front.php?a=b&c=d /front.php /front.php front.php on 127.0.0.1 hello.test",
	} {
		if code, body := get(url); code != 200 || body != want {
			t.Errorf("%s: %d %q, want %q", url, code, body, want)
		}
	}
	for _, v := range older[1:] {
		if code, body := get("https://php" + strings.ReplaceAll(v, ".", "") + ".test/"); body != v+" " {
			t.Errorf("PHP %s: %d %.200q (want the version and no missing extensions)", v, code, body)
		}
	}
	if _, body := get("https://hello.test/ext.php"); !strings.HasPrefix(body, "|128M|") || !strings.Contains(filepath.ToSlash(body), "generated/php/hello") {
		t.Errorf("missing extensions | memory | php.ini: %s", body)
	}
	if code, body := read(client.PostForm("https://hello.test/post.php", map[string][]string{"name": {"Zoë"}, "big": {strings.Repeat("x", 3<<20)}})); body != "Zoë 3145728" {
		t.Errorf("post: %d %.200q", code, body)
	}

	// PHP 7.4 and 8.0 still read options from some addresses (CVE-2024-4577): Apache refuses those for every project
	for _, url := range []string{"https://old.test/index.php?%ADd+allow_url_include%3d1+%ADd+auto_prepend_file%3dphp://input", "https://old.test/index.php?-s",
		"https://old.test/index.php?a+%ADs", "https://old.test/index.php?%2ds", "https://hello.test/index.php?-s", "https://hello.test/index.php?%ads"} {
		if code, body := get(url); code != 403 || strings.Contains(body, "<?php") || strings.Contains(body, "&lt;?php") {
			t.Errorf("%s: %d %.80q, want 403", url, code, body)
		}
	}
	for _, url := range []string{"https://old.test/index.php?page=a-b", "https://old.test/index.php?my-page"} { // ordinary addresses with "-" still work
		if code, body := get(url); code != 200 {
			t.Errorf("%s: %d %.80q, want 200", url, code, body)
		}
	}

	// PHP 7.4 logs in to MySQL 8.4 first, before anything else has, so no login is cached
	cr, err := e.CreateDatabase("old_app")
	if err != nil {
		t.Fatal(err)
	}
	write("old/public/db.php", fmt.Sprintf(`<?php $m = new mysqli("127.0.0.1", %q, %q, %q, %d); echo $m->query("SELECT 'db ok'")->fetch_row()[0];`, cr.User, cr.Password, cr.Database, cr.Port))
	if code, body := get("https://old.test/db.php"); body != "db ok" {
		t.Errorf("PHP 7.4 and MySQL: %d %.300q", code, body)
	}
	write("old/public/pdo.php", fmt.Sprintf(`<?php $p = new PDO("mysql:host=127.0.0.1;port=%d;dbname=%s", %q, %q); echo $p->query("SELECT 'pdo ok'")->fetchColumn();`, cr.Port, cr.Database, cr.User, cr.Password))
	if code, body := get("https://old.test/pdo.php"); body != "pdo ok" {
		t.Errorf("PHP 7.4 and MySQL through PDO: %d %.300q", code, body)
	}

	if _, body := get("https://hello.test/env.php"); body != "[] ok" {
		t.Errorf("a project sees the service's own environment: %s", body)
	}
	if err := e.UpdateSite("old", SitePatch{PHP: &v85}); err != nil { // a change while everything runs
		t.Fatal(err)
	}
	for _, l := range e.Apply() {
		t.Log("apply again: ", l)
	}
	if code, body := get("https://old.test/"); body != "php=8.5 300M" {
		t.Errorf("after a change: %d %q", code, body)
	}

	// what must never be served
	for _, url := range []string{"https://hello.test/.env", "https://hello.test/.env.", "https://hello.test/.ENV", "https://hello.test/.Git/config", "https://hello.test/index.PHP", "https://hello.test/.env%20", "https://hello.test/ENV~1",
		"https://hello.test/.env::$DATA", "https://hello.test/.env%3A%3A$DATA", "https://hello.test/%2eenv", "https://old.test/../secret.txt", "https://old.test/..%5csecret.txt",
		"https://hello.test/index.php.", "https://hello.test/index.php%20", "https://hello.test/index.php::$DATA", "https://hello.test/index.php%3A%3A$DATA",
		"https://hello.test/.localsites-php/php-cgi.exe", "https://hello.test/.localsites-php/php-cgi.exe?-i", "https://hello.test/.localsites-php/php-cgi.exe/index.php",
		"https://hello.test/.localsites-php/php.exe", "https://hello.test/.ENV", "https://hello.test/.Git/config", "https://hello.test/index.PHP"} {
		code, body := get(url)
		t.Logf("%d %.60q %s", code, body, url)
		for _, secret := range []string{"never-served", "outside the web root", "<?php", "PHP Version", "&lt;?php", "MZ"} {
			if strings.Contains(body, secret) {
				t.Errorf("%s gives away %q", url, secret)
			}
		}
	}
	if code, body := get("https://broken.test/"); code != 500 || strings.Contains(body, "boom") {
		t.Errorf("an error in PHP: %d %q", code, body)
	}
	if b, _ := os.ReadFile(filepath.Join(e.P.SiteLogs, "broken-php.log")); !strings.Contains(string(b), "boom") {
		t.Errorf("the project's PHP log misses its error: %q", b)
	}

	// while PHP runs, it listens on nothing
	done := make(chan string, 1)
	go func() { _, body := get("https://hello.test/slow.php"); done <- body }()
	time.Sleep(time.Second)
	out, err := exec.Command("powershell", "-NoProfile", "-Command",
		`$p = @(Get-Process php-cgi); "running $($p.Count)"; "listening $(@(Get-NetTCPConnection -State Listen | Where-Object { $_.OwningProcess -in $p.Id }).Count + @(Get-NetUDPEndpoint | Where-Object { $_.OwningProcess -in $p.Id }).Count)"`).CombinedOutput()
	if got := strings.Join(strings.Fields(string(out)), " "); got != "running 1 listening 0" {
		t.Errorf("PHP: %s %v", got, err)
	}
	if body := <-done; body != "done" {
		t.Errorf("slow page: %q", body)
	}

	// how long a page takes, with PHP started for each one
	for i := range 300 {
		body := "<?php class C" + fmt.Sprint(i) + " {\n"
		for m := range 40 {
			body += fmt.Sprintf("  public function m%d($a) { if ($a > 1) { return array_map(fn($x) => $x * 2, [$a, 2, 3]); } return null; }\n", m)
		}
		write(fmt.Sprintf("hello/lib/c%d.php", i), body+"}\n")
	}
	write("hello/big.php", `<?php for ($i = 0; $i < 300; $i++) require __DIR__ . "/lib/c$i.php"; echo "big";`)
	for _, page := range []string{"index.php", "big.php"} {
		get("https://hello.test/" + page)
		began := time.Now()
		for range 20 {
			get("https://hello.test/" + page)
		}
		t.Logf("%s: %v a page", page, (time.Since(began) / 20).Round(time.Millisecond))
		write("hello/"+page, `<?php echo "edited";`) // an edit shows at once, whatever PHP keeps from the last run
		if _, body := get("https://hello.test/" + page); body != "edited" {
			t.Errorf("%s after an edit: %.60q", page, body)
		}
	}
	if n, _ := os.ReadFile(filepath.Join(e.P.Logs, "apache-error.log")); strings.Contains(string(n), "AH00428") {
		t.Errorf("Apache's workers crashed:\n%s", tailOf(filepath.Join(e.P.Logs, "apache-error.log")))
	}
}
