package engine

import (
	"github.com/localsites/localsites/internal/config"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorktreesOf(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	main := filepath.Join(root, "shop")
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=T", "-c", "user.email=t@x", "-c", "init.defaultBranch=main", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	os.MkdirAll(main, 0o755)
	git(main, "init")
	os.WriteFile(filepath.Join(main, "index.php"), []byte("<?php"), 0o644)
	git(main, "add", ".")
	git(main, "commit", "-m", "first")
	feature := filepath.Join(root, ".worktrees", "shop", "feature-x")
	git(main, "worktree", "add", "-b", "feature/x", feature)
	detached := filepath.Join(root, "detached")
	git(main, "worktree", "add", "--detach", detached)
	gone := filepath.Join(root, "gone")
	git(main, "worktree", "add", "-b", "gone", gone)
	os.RemoveAll(gone)

	got := worktreesOf(main)
	byName := map[string]worktree{}
	for _, w := range got {
		byName[w.Name] = w
	}
	if len(got) != 2 {
		t.Fatalf("worktrees = %+v", got)
	}
	if w := byName["feature-x"]; w.Branch != "feature/x" || realPath(w.Path) != realPath(feature) {
		t.Errorf("feature worktree = %+v", w)
	}
	if w := byName["detached"]; len(w.Branch) != 7 {
		t.Errorf("a detached worktree shows the start of its commit, got %+v", w)
	}
	if m := mainOf(feature); realPath(m) != realPath(main) {
		t.Errorf("mainOf = %q", m)
	}
	if mainOf(main) != "" || worktreesOf(feature) != nil {
		t.Error("a normal project and a worktree must not list worktrees")
	}
}

func TestDBCopyName(t *testing.T) {
	none := func(string) bool { return false }
	if got := dbCopyName("shop", "feature/X", none); got != "shop_feature_x" {
		t.Errorf("got %q", got)
	}
	taken := map[string]bool{"shop_a": true, "shop_a_2": true}
	if got := dbCopyName("shop", "a", func(n string) bool { return taken[n] }); got != "shop_a_3" {
		t.Errorf("got %q", got)
	}
	long := dbCopyName(strings.Repeat("d", 60), "feature/long-name", none)
	if len(long) != 63 { // PostgreSQL cuts longer names short
		t.Errorf("len %d: %q", len(long), long)
	}
	a := dbCopyName(strings.Repeat("d", 64), "x", func(n string) bool { return n == strings.Repeat("d", 64) })
	if a != strings.Repeat("d", 63) {
		t.Errorf("unique name %q", a)
	}
}

func TestWorktreeOverridden(t *testing.T) {
	parent := SiteView{Site: config.Site{Enabled: true, Domain: "shop.test", PHP: "8.4", EnvVars: map[string]string{"A": "1"}}}
	inh := inheritFrom(parent, "feature/x")
	if worktreeOverridden(inh, parent, "feature/x") {
		t.Error("a copy equal to the inherited settings is not overridden")
	}
	toggled := inh
	toggled.Enabled = false
	toggled.EnvVars = map[string]string{"A": "1"}
	toggled.WorktreeCreatedBy, toggled.WorktreeDBCopy, toggled.Database = "cli", "shop_x", "shop_x"
	if worktreeOverridden(toggled, parent, "feature/x") {
		t.Error("switching on or off, and the creation notes, must not count as overridden")
	}
	changed := toggled
	changed.PHP = "8.2"
	if !worktreeOverridden(changed, parent, "feature/x") {
		t.Error("another PHP version is an override")
	}
	changed = toggled
	changed.EnvVars = nil
	if !worktreeOverridden(changed, parent, "feature/x") {
		t.Error("dropping an environment variable is an override")
	}
}

func TestWorktreeFieldOverrides(t *testing.T) {
	parent := SiteView{Site: config.Site{Enabled: true, Domain: "shop.test", PHP: "8.4", Docroot: "public", EnvVars: map[string]string{"A": "1"}}}
	inh := inheritFrom(parent, "feature/x")
	saved := inh
	saved.PHP, saved.Enabled, saved.PerField, saved.Overrides = "8.2", false, true, []string{"php"}
	got := applyOverrides(inh, saved)
	if got.PHP != "8.2" || got.Enabled || got.Docroot != "public" || got.Domain != "feature-x.shop.test" {
		t.Fatalf("only php is overridden: %+v", got)
	}
	// the project changes: the fields that aren't overridden follow it
	parent.Docroot, parent.EnvVars = "web", map[string]string{"B": "2"}
	got = applyOverrides(inheritFrom(parent, "feature/x"), saved)
	if got.PHP != "8.2" || got.Docroot != "web" || got.EnvVars["B"] != "2" {
		t.Fatalf("others follow the project: %+v", got)
	}
	// an older full copy: what differs from the project is what it overrides
	full := inheritFrom(parent, "feature/x")
	full.PHP, full.Xdebug = "8.1", true
	if d := diffFields(full, inheritFrom(parent, "feature/x")); strings.Join(d, ",") != "php,xdebug" {
		t.Fatalf("diffFields = %v", d)
	}
}

func TestWorktreeResetKeepsOnOff(t *testing.T) {
	for _, on := range []bool{true, false} { // the project's state is the opposite of the worktree's
		parent := SiteView{Site: config.Site{Enabled: !on, Domain: "shop.test", PHP: "8.4"}}
		wt := inheritFrom(parent, "feature/x")
		wt.Enabled = on
		got := applyOverrides(inheritFrom(parent, "feature/x"), *resetEntry(SiteView{Site: wt}))
		if got.Enabled != on || len(got.Overrides) != 0 {
			t.Fatalf("worktree on=%v after a reset: %+v", on, got)
		}
	}
}

func TestEnvIsAddonPG(t *testing.T) {
	for env, ok := range map[string]bool{
		"DB_HOST=127.0.0.1\nDB_PORT=5433\n":      true,
		"DB_HOST=localhost\nDB_PORT=\"5433\"\n":  true,
		"DB_PORT=5433\n":                         true,
		"DB_HOST=127.0.0.1\n":                    false, // 5432, another server
		"DB_HOST=db.example.com\nDB_PORT=5433\n": false,
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(env), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := envIsAddonPG(dir, 5433); (err == nil) != ok {
			t.Errorf("%q: %v", env, err)
		}
	}
}
