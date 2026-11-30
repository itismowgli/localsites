package terminal

import (
	"os"
	"path/filepath"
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
