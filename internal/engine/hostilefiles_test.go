//go:build !windows

package engine

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/localsites/localsites/internal/config"
)

// sandboxEngine is an engine in its own throwaway folder; nothing is started.
func sandboxEngine(t *testing.T) (string, *Engine) {
	t.Helper()
	home, err := os.MkdirTemp("", "lsh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("LOCALSITES_HOME", home)
	t.Setenv("LOCALSITES_SECRETS", "file")
	t.Setenv("LOCALSITES_NO_BREW", "1")
	e, err := New()
	if err != nil {
		t.Fatal(err)
	}
	return home, e
}

// A project can come from a stranger, with files that are links to a device that never ends. A pipe
// stands in for one here: reading it waits forever. Listing the projects must not.
func TestProjectFilesThatNeverEnd(t *testing.T) {
	home, e := sandboxEngine(t)
	pipe := filepath.Join(home, "pipe")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{config.ProjectFile, ".env", "wp-config.php", "package.json", "composer.json", "composer.lock", ".nvmrc"} {
		root := filepath.Join(home, "sites-"+name)
		dir := filepath.Join(root, "shop")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if name == ".nvmrc" { // only read for a Node project
			_ = os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"dependencies":{"next":"1"},"scripts":{"dev":"next"}}`), 0o644)
		}
		if err := os.Symlink(pipe, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
		if err := e.Store.Update(func(c *config.Config) error {
			c.Settings.SitesRoot, c.Settings.Roots = root, []config.Root{{Path: root, Label: "localhost"}}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		done := make(chan int, 1)
		go func() { n := len(e.Sites()); _, _ = e.SiteContext("shop"); done <- n }()
		select {
		case n := <-done:
			if n != 1 {
				t.Errorf("%s: %d projects listed, want 1", name, n)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: listing the projects waits for a file that never ends", name)
		}
	}
}

// A cloned project whose .env is a link to a file that doesn't exist yet must not make LocalSites create that file.
func TestNewProjectEnvIsALink(t *testing.T) {
	home, e := sandboxEngine(t)
	dir, outside := filepath.Join(home, "shop"), filepath.Join(home, "outside")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, ".env.example"), []byte("APP_URL=\n"), 0o644)
	if err := os.Symlink(outside, filepath.Join(dir, ".env")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := (&npJob{path: dir, e: e}).stepEnv(); err == nil {
		t.Error("a linked .env was accepted")
	}
	if exists(outside) {
		t.Error("wrote a file outside the project")
	}
}
