package api

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFileInside(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "shop")
	_ = os.MkdirAll(filepath.Join(dir, "app"), 0o755)
	_ = os.WriteFile(filepath.Join(base, "secret"), []byte("x"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "app", "a.php"), []byte("x"), 0o600)
	if err := os.Symlink(filepath.Join(base, "secret"), filepath.Join(dir, "link.php")); err != nil {
		t.Skip(err)
	}
	if p, err := fileInside(dir, "app/a.php"); err != nil || filepath.Base(p) != "a.php" {
		t.Errorf("app/a.php: %q %v", p, err)
	}
	for _, f := range []string{"../secret", "link.php", "app", "app/../../secret", "none.php", filepath.Join(base, "secret")} {
		if p, err := fileInside(dir, f); err == nil {
			t.Errorf("%s opened %s", f, p)
		}
	}
}
