//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/localsites/localsites/internal/engine"
)

// localsites.yaml comes with a cloned project and can change with a pull: what it asks for is checked each time.
func TestProjectFileIsChecked(t *testing.T) {
	ev := setup(t)
	write(t, filepath.Join(ev.sites, "zoo", "index.php"), `<?php echo "zoo";`)
	ev.set("zoo", engine.SitePatch{Enabled: on(), PHP: str("8.5")})
	ev.set("hello", engine.SitePatch{Enabled: on(), PHP: str("8.5")})
	if err := os.Symlink(ev.home, filepath.Join(ev.sites, "hello", "out")); err != nil {
		t.Fatal(err)
	}
	for _, y := range []string{"domain: zoo.test\n", "domain: \"hi.test\\n    Alias /root /\"\n", "domain: example.com\n", "docroot: ../../..\n", "docroot: out\n", "docroot: \"a\\\"\\nAlias /root /\"\n", "php: \"8.5\\nx\"\n", "database: \"a`b\"\n"} {
		write(t, filepath.Join(ev.sites, "hello", "localsites.yaml"), y)
		ev.e.Apply()
		s, _ := siteIn(ev.e, "hello")
		if s.Domain != "hello.test" || s.Docroot != "" || s.PHP != "8.5" || s.Database != "" || !strings.Contains(strings.Join(s.Problems, "\n"), "localsites.yaml") {
			t.Errorf("%q: domain %q docroot %q php %q db %q problems %q", y, s.Domain, s.Docroot, s.PHP, s.Database, s.Problems)
		}
		if c, _ := os.ReadFile(filepath.Join(ev.e.P.Generated, "httpd.conf")); strings.Contains(string(c), "Alias /root") {
			t.Errorf("%q reached the web server's config", y)
		}
		if _, body := ev.get("https://zoo.test/"); body != "zoo" {
			t.Errorf("%q: zoo.test shows %q", y, body)
		}
	}
	// a proper file still works
	write(t, filepath.Join(ev.sites, "hello", "web", "index.php"), `<?php echo "from web";`)
	write(t, filepath.Join(ev.sites, "hello", "localsites.yaml"), "domain: hi.test\nphp: \"8.5\"\ndocroot: web\ndatabase: hi\n")
	ev.e.Apply()
	if _, body := ev.get("https://hi.test/"); body != "from web" {
		t.Fatalf("a proper file: %q", body)
	}
}
