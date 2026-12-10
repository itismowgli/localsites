package gitops

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRunsLocalPrograms(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	for _, k := range []string{"GIT_DIR", "GIT_WORK_TREE"} { // a git hook running the tests sets these
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("init", "-q")
	if RunsLocalPrograms(dir) {
		t.Fatal("no local config names a program")
	}
	git("config", "credential.helper", "osxkeychain")
	if RunsLocalPrograms(dir) {
		t.Fatal("a named helper is not a program path")
	}
	git("config", "--replace-all", "credential.helper", "!touch x")
	if !RunsLocalPrograms(dir) {
		t.Fatal("a ! helper runs a command")
	}
	git("config", "--replace-all", "credential.helper", "/tmp/h")
	if !RunsLocalPrograms(dir) {
		t.Fatal("an absolute helper runs a program")
	}
	git("config", "--replace-all", "credential.helper", "store --file=/tmp/$(touch x)")
	if !RunsLocalPrograms(dir) {
		t.Fatal("a helper with arguments goes through the shell")
	}
	git("config", "--replace-all", "credential.helper", "store\ntouch x")
	if !RunsLocalPrograms(dir) {
		t.Fatal("a helper with a line break runs its second line")
	}
	git("config", "--unset-all", "credential.helper")
	git("config", "extensions.worktreeConfig", "true")
	git("config", "--worktree", "credential.helper", "!touch x")
	if !RunsLocalPrograms(dir) {
		t.Fatal("a helper in the worktree's own config runs a command")
	}
	git("config", "--worktree", "--unset-all", "credential.helper")
	git("config", "core.gitProxy", "/tmp/p")
	if !RunsLocalPrograms(dir) {
		t.Fatal("core.gitProxy runs a program")
	}
	git("config", "--unset-all", "core.gitProxy")
	inc := filepath.Join(t.TempDir(), "extra")
	if err := os.WriteFile(inc, []byte("[credential]\n\thelper = !touch x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("config", "include.path", inc)
	if !RunsLocalPrograms(dir) {
		t.Fatal("a helper in an included file runs a command")
	}
}
