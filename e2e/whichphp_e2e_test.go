//go:build e2e

package e2e

import (
	"path/filepath"
	"testing"

	"github.com/localsites/localsites/internal/engine"
	lsruntime "github.com/localsites/localsites/internal/runtime"
)

// The php and composer shims ask which PHP a folder gets on every run: the answer comes from a recent project
// list, follows a change of PHP version at once, and says nothing for folders outside every project.
func TestWhichPHPIsQuickAndFresh(t *testing.T) {
	ev := setup(t)
	vs := lsruntime.PHPVersions()
	if len(vs) < 2 {
		t.Skip("needs two PHP versions")
	}
	a, b := vs[0].Version, vs[len(vs)-1].Version
	write(t, filepath.Join(ev.sites, "hello", "src", "deep", "x.php"), "<?php")
	ev.set("hello", engine.SitePatch{PHP: &a})
	if got := ev.e.WhichPHP(filepath.Join(ev.sites, "hello", "src", "deep")); got.Project != "hello" || got.Version != a || got.Bin == "" || got.MySQLSocket != ev.e.P.Socket("mysql") {
		t.Fatalf("nested folder: %+v", got)
	}
	ev.set("hello", engine.SitePatch{PHP: &b}) // a settings change rebuilds the list straight away
	if got := ev.e.WhichPHP(filepath.Join(ev.sites, "hello")); got.Version != b {
		t.Fatalf("after switching to PHP %s: %+v", b, got)
	}
	if got := ev.e.WhichPHP(t.TempDir()); got.Project != "" || got.Bin != "" || got.MySQLSocket != "" {
		t.Fatalf("outside every project: %+v", got)
	}
}
