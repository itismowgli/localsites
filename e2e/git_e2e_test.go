//go:build e2e

package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/localsites/localsites/internal/engine"
	"github.com/localsites/localsites/internal/gitops"
)

// The git methods end to end: dirty status, commit, publish, refused push, stash, discard, smart pull, auto fetch.
func TestGitMethods(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	ev := setup(t)
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=T", "-c", "user.email=t@x", "-c", "init.defaultBranch=main", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	remote := filepath.Join(ev.home, "origin.git")
	git(ev.home, "init", "--bare", "-b", "main", remote)
	proj := filepath.Join(ev.sites, "hello")
	git(proj, "init")
	git(proj, "config", "user.name", "T")
	git(proj, "config", "user.email", "t@x")
	git(proj, "remote", "add", "origin", remote)
	git(proj, "add", ".")
	git(proj, "commit", "-m", "first")
	ev.set("hello", engine.SitePatch{Enabled: on(), PHP: str("8.5")})

	call := func(method string, p engine.GitParams) any {
		t.Helper()
		out, err := ev.e.Git(method, "hello", p)
		if err != nil {
			t.Fatalf("%s: %v", method, err)
		}
		return out
	}
	status := func() gitops.Status { return call("git.status", engine.GitParams{}).(gitops.Status) }

	if st := status(); st.Upstream != "" || st.Ahead != 0 {
		t.Fatalf("fresh: %+v", st)
	}
	if r := call("git.push", engine.GitParams{}).(gitops.PushResult); r.Rejected || status().Upstream != "origin/main" {
		t.Fatalf("publish: %+v", r)
	}
	os.WriteFile(filepath.Join(proj, "page.php"), []byte("<?php"), 0o644)
	if st := status(); len(st.Files) == 0 {
		t.Fatalf("dirty status: %+v", st)
	}
	call("git.stash", engine.GitParams{Message: "wip"})
	if l := call("git.stash_list", engine.GitParams{}).([]gitops.Stash); len(l) != 1 {
		t.Fatalf("stash list: %+v", l)
	}
	call("git.stash_pop", engine.GitParams{})
	if d := call("git.diff", engine.GitParams{File: "page.php"}).(gitops.DiffResult); d.Text == "" {
		t.Fatal("empty diff for a new file")
	}
	call("git.commit", engine.GitParams{Message: "page", Files: []string{"page.php"}})
	if st := status(); !st.Clean || st.Ahead != 1 {
		t.Fatalf("after commit: %+v", st)
	}
	os.WriteFile(filepath.Join(proj, "junk.txt"), []byte("x"), 0o644)
	call("git.discard", engine.GitParams{Files: []string{"junk.txt"}})
	if !status().Clean {
		t.Fatal("discard left changes")
	}
	// A colleague pushes: auto fetch sees it (no pull), then a dirty smart pull asks first
	other := filepath.Join(ev.home, "other")
	git(ev.home, "clone", remote, other)
	git(other, "config", "user.name", "T")
	git(other, "config", "user.email", "t@x")
	call("git.push", engine.GitParams{})
	git(other, "pull", "--quiet")
	os.WriteFile(filepath.Join(other, "theirs.txt"), []byte("t"), 0o644)
	git(other, "add", ".")
	git(other, "commit", "-m", "theirs")
	git(other, "push")
	if ev.e.AutoFetch() < 1 {
		t.Fatal("auto fetch skipped the project")
	}
	if st := status(); st.Behind != 1 || st.Fetched == "" {
		t.Fatalf("after auto fetch: %+v", st)
	}
	if _, err := os.Stat(filepath.Join(proj, "theirs.txt")); err == nil {
		t.Fatal("auto fetch must not pull")
	}
	os.WriteFile(filepath.Join(proj, "mine.txt"), []byte("m"), 0o644)
	if r := call("git.pull", engine.GitParams{}).(gitops.PullResult); !r.NeedsStash {
		t.Fatalf("dirty pull: %+v", r)
	}
	if r := call("git.pull", engine.GitParams{Stash: true}).(gitops.PullResult); r.NeedsStash || r.Conflicts {
		t.Fatalf("stash pull: %+v", r)
	}
	if st := status(); st.Behind != 0 || len(st.Files) != 1 {
		t.Fatalf("after stash pull: %+v", st)
	}
	// turned off: nothing is fetched
	off := false
	if _, err := ev.e.UpdateSettings(engine.SettingsPatch{GitAutoFetch: &off}); err != nil {
		t.Fatal(err)
	}
	if ev.e.AutoFetch() != 0 {
		t.Fatal("auto fetch ran while turned off")
	}
}
