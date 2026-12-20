package terminal

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func fakeCLI(t *testing.T, dir string) string {
	p := filepath.Join(dir, "cli", "localsites")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSetupIdempotentAndReplacesStale(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh shims and shell settings files")
	}
	d := t.TempDir()
	cli := fakeCLI(t, d)
	bin := filepath.Join(d, "bin")
	os.MkdirAll(bin, 0o755)
	os.WriteFile(filepath.Join(bin, "php"), []byte("stale"), 0o644)
	os.Symlink("/nonexistent", filepath.Join(bin, "localsites"))
	for i := 0; i < 2; i++ {
		r, err := Setup(bin, cli)
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Installed) != 3 || r.PathLine != `export PATH="`+bin+`:$PATH"` {
			t.Fatalf("result %+v", r)
		}
	}
	b, _ := os.ReadFile(filepath.Join(bin, "php"))
	if !strings.Contains(string(b), "which-php") || strings.Contains(string(b), "stale") {
		t.Fatalf("php shim not replaced: %s", b)
	}
	if got, _ := os.Readlink(filepath.Join(bin, "localsites")); got != cli {
		t.Fatalf("link points to %q", got)
	}
	if fi, _ := os.Stat(filepath.Join(bin, "php")); fi.Mode()&0o111 == 0 {
		t.Fatal("php not executable")
	}
	if _, err := Setup(bin, ""); err == nil {
		t.Fatal("want error without a CLI")
	}
}

func TestOnPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh shims and shell settings files")
	}
	home := t.TempDir()
	bin := filepath.Join(home, "Library", "Application Support", "LocalSites", "bin")
	if OnPath(bin, home) {
		t.Fatal("empty home is not on PATH")
	}
	os.WriteFile(filepath.Join(home, ".zshrc"), []byte("# export PATH=\""+bin+":$PATH\"\n"), 0o644)
	if OnPath(bin, home) {
		t.Fatal("a comment does not count")
	}
	os.WriteFile(filepath.Join(home, ".zshrc"), []byte("export PATH=\"$HOME/Library/Application Support/LocalSites/bin:$PATH\"\n"), 0o644)
	if !OnPath(bin, home) {
		t.Fatal("$HOME form not found")
	}
	os.Remove(filepath.Join(home, ".zshrc"))
	os.MkdirAll(filepath.Join(home, ".config", "fish"), 0o755)
	os.WriteFile(filepath.Join(home, ".config", "fish", "config.fish"), []byte("fish_add_path "+bin+"\n"), 0o644)
	if !OnPath(bin, home) {
		t.Fatal("fish config not found")
	}
}

func TestStatus(t *testing.T) {
	d := t.TempDir()
	bin := filepath.Join(d, "bin")
	if s := StatusOf(bin, d); len(s.Installed) != 0 || s.OnPath {
		t.Fatalf("%+v", s)
	}
	if _, err := Setup(bin, fakeCLI(t, d)); err != nil {
		t.Fatal(err)
	}
	if s := StatusOf(bin, d); len(s.Installed) != 3 {
		t.Fatalf("%+v", s)
	}
}

// The shims run the real shell: a fake localsites answers "bin\nsocket", a fake php prints its arguments.
func TestShimPassesProjectMySQLSocket(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh shims")
	}
	d, err := os.MkdirTemp("", "ls") // short: unix socket paths are limited to about 104 characters
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(d)
	dir := filepath.Join(d, "a b") // a space, like ~/Library/Application Support
	os.MkdirAll(dir, 0o755)
	sock := filepath.Join(dir, "s")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	php := filepath.Join(dir, "php8")
	os.WriteFile(php, []byte("#!/bin/sh\nfor a; do echo \"[$a]\"; done\n"), 0o755)
	cli := filepath.Join(dir, "localsites")
	os.WriteFile(cli, []byte("#!/bin/sh\n[ \"$1 $2\" = \"which-php --socket\" ] || exit 1\necho \"$FAKE_PHP\"\necho \"$FAKE_SOCK\"\n"), 0o755)
	bin := filepath.Join(d, "bin")
	if _, err := Setup(bin, cli); err != nil {
		t.Fatal(err)
	}
	run := func(shim, socket string) string {
		cmd := exec.Command(filepath.Join(bin, shim), "-v")
		cmd.Env = append(os.Environ(), "FAKE_PHP="+php, "FAKE_SOCK="+socket)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v %s", shim, err, out)
		}
		return string(out)
	}
	want := "[-d]\n[mysqli.default_socket=" + sock + "]\n[-d]\n[pdo_mysql.default_socket=" + sock + "]\n[-v]\n"
	if got := run("php", sock); got != want {
		t.Fatalf("php in a project:\n%s", got)
	}
	if got := run("php", ""); got != "[-v]\n" {
		t.Fatalf("php outside a project must run unchanged:\n%s", got)
	}
	if got := run("php", filepath.Join(dir, "gone")); got != "[-v]\n" {
		t.Fatalf("no socket file, no setting:\n%s", got)
	}
	comp := filepath.Join(dir, "composer")
	os.WriteFile(comp, []byte("x"), 0o755)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	if got := run("composer", sock); got != want[:len(want)-5]+"["+comp+"]\n[-v]\n" {
		t.Fatalf("composer in a project:\n%s", got)
	}
}

func TestRefreshOnlyRewritesOldShims(t *testing.T) {
	d := t.TempDir()
	cli := fakeCLI(t, d)
	bin := filepath.Join(d, "bin")
	Refresh(bin, cli)
	if _, err := os.Stat(filepath.Join(bin, "php")); err == nil {
		t.Fatal("Refresh must not create shims for someone who never set them up")
	}
	os.MkdirAll(bin, 0o755)
	os.WriteFile(filepath.Join(bin, "php"), []byte("old"), 0o755)
	Refresh(bin, cli)
	if b, _ := os.ReadFile(filepath.Join(bin, "php")); !strings.Contains(string(b), "which-php --socket") {
		t.Fatalf("not upgraded: %s", b)
	}
}
