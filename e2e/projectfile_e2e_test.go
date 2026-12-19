//go:build e2e

package e2e

import (
	"os"
	"os/exec"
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
	// one refused value doesn't take the others with it; a slash or capitals are forgiven
	write(t, filepath.Join(ev.sites, "hello", "web", "index.php"), `<?php echo "from web";`)
	write(t, filepath.Join(ev.sites, "hello", "localsites.yaml"), "domain: example.com\ndocroot: /web\n")
	ev.e.Apply()
	if _, body := ev.get("https://hello.test/"); body != "from web" {
		t.Fatalf("a refused domain dropped the web root: %q", body)
	}
	write(t, filepath.Join(ev.sites, "hello", "localsites.yaml"), "domain: Hi.test\n")
	if s, _ := siteIn(ev.e, "hello"); s.Domain != "hi.test" {
		t.Fatalf("capitals: %s %v", s.Domain, s.Problems)
	}
	// an address another project's file gave it, or a worktree's, is taken too
	write(t, filepath.Join(ev.sites, "zoo", "localsites.yaml"), "domain: zoonew.test\n")
	for _, a := range [][]string{{"init", "-q"}, {"add", "."}, {"commit", "-qm", "first"}} {
		if out, err := exec.Command("git", append([]string{"-C", filepath.Join(ev.sites, "zoo"), "-c", "user.name=T", "-c", "user.email=t@x", "-c", "commit.gpgsign=false"}, a...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	if _, err := ev.e.WorktreeAdd("zoo", "topic", engine.WorktreeAddOptions{NoInstall: true}); err != nil {
		t.Fatal(err)
	}
	if s, _ := siteIn(ev.e, "zoo@topic"); s.Domain != "topic.zoonew.test" {
		t.Fatalf("the worktree is at %s", s.Domain)
	}
	// (two files that ask for the same one: neither gets it)
	for d, zoo := range map[string]string{"zoonew.test": "zoo.test", "topic.zoonew.test": "zoonew.test"} {
		write(t, filepath.Join(ev.sites, "hello", "localsites.yaml"), "domain: "+d+"\n")
		s, _ := siteIn(ev.e, "hello")
		if z, _ := siteIn(ev.e, "zoo"); s.Domain != "hello.test" || s.URL != "https://hello.test" || z.Domain != zoo || !strings.Contains(strings.Join(s.Problems, "\n"), d) {
			t.Errorf("%s: hello is at %s (%v), zoo at %s", d, s.Domain, s.Problems, z.Domain)
		}
	}
	// a proper file still works
	write(t, filepath.Join(ev.sites, "hello", "localsites.yaml"), "domain: hi.test\nphp: \"8.5\"\ndocroot: web\ndatabase: hi\n")
	ev.e.Apply()
	if _, body := ev.get("https://hi.test/"); body != "from web" {
		t.Fatalf("a proper file: %q", body)
	}
}
