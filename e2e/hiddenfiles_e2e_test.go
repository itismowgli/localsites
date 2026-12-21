//go:build e2e

package e2e

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/localsites/localsites/internal/engine"
	lsruntime "github.com/localsites/localsites/internal/runtime"
)

// A project's secrets, its Git history and the source of its PHP files are never served, however the address is
// written: file names on macOS and Windows ignore upper and lower case, so Apache's and nginx's rules must too.
func TestHiddenFilesStayHidden(t *testing.T) {
	for _, server := range []string{"apache", "nginx"} {
		t.Run(server, func(t *testing.T) {
			ev := setup(t)
			if _, _, _, ok := lsruntime.Nginx(); server == "nginx" && !ok {
				t.Skip("nginx not installed") // optional: GitHub's machines have none
			}
			write(t, filepath.Join(ev.sites, "hello", ".git", "config"), "[remote] never-served\n")
			write(t, filepath.Join(ev.sites, "hello", "sub", ".git", "HEAD"), "never-served\n")
			write(t, filepath.Join(ev.sites, "hello", ".well-known", "ok.txt"), "well-known\n")
			write(t, filepath.Join(ev.sites, "hello", "about.github.txt"), "about\n")
			ev.set("hello", engine.SitePatch{Enabled: on(), PHP: str("8.5"), Server: str(server)})
			for _, u := range []string{"/.env", "/.ENV", "/.Env", "/%2eENV", "/.htaccess", "/.HTACCESS", "/.git/config", "/.GIT/config", "/.git/CONFIG", "/%2egit/config", "//.git//config", "/sub/.git/HEAD",
				"/index.PHP", "/Index.Php", "/index.pHp"} {
				code, body := ev.get("https://hello.test" + u)
				if strings.Contains(body, "never-served") || strings.Contains(body, "<?php") || strings.Contains(body, "RewriteRule") {
					t.Errorf("%s: %d %.60q", u, code, body)
				}
			}
			for u, want := range map[string]string{"/.well-known/ok.txt": "well-known\n", "/about.github.txt": "about\n", "/": "php=8.5 via=direct"} {
				if code, body := ev.get("https://hello.test" + u); code != 200 || body != want {
					t.Errorf("%s: %d %.60q", u, code, body)
				}
			}
		})
	}
}
