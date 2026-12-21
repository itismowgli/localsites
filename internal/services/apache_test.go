package services

import (
	"strings"
	"testing"
)

func TestApacheCGIGuard(t *testing.T) {
	win := ApacheSite{Folder: "a", CGI: `C:\php\php-cgi.exe`, CGIIni: `C:\php.ini`}.php()
	for _, want := range []string{"RewriteEngine On", `^[^=]*$`, `(^|\+)(-|%2d|%ad|%c2%ad) [NC]`, "[F]"} {
		if !strings.Contains(win, want) {
			t.Errorf("Windows output misses %q:\n%s", want, win)
		}
	}
	if unix := (ApacheSite{Folder: "a", FPMSock: "/s"}).php(); strings.Contains(unix, "Rewrite") {
		t.Errorf("PHP-FPM output changed:\n%s", unix)
	}
}
