package config

import (
	"os"
	"path/filepath"
	"testing"
)

// localsites.yaml comes with a project: whatever it says, only checked values come out.
func FuzzLoadProject(f *testing.F) {
	for _, s := range []string{"domain: shop.test\nphp: '8.4'\ndocroot: public\ndatabase: shop", "docroot: ../x", "docroot: link", "a: &a [*a]",
		"domain: [1]", "{", "php: 8.10", "domain: \"a\\nb.test\"", "a: &x {b: 1}\n<<: *x", "docroot: \"x\\0y\""} {
		f.Add([]byte(s))
	}
	dir := f.TempDir()
	if err := os.Symlink(os.TempDir(), filepath.Join(dir, "link")); err != nil {
		f.Skip("links can't be made here:", err)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		if err := os.WriteFile(filepath.Join(dir, ProjectFile), b, 0o600); err != nil {
			t.Fatal(err)
		}
		p, _ := LoadProject(dir, "test")
		if p == nil {
			return
		}
		if p.PHP != "" && !phpRe.MatchString(p.PHP) || p.Database != "" && !ValidDatabaseName(p.Database) ||
			p.Docroot != "" && (!filepath.IsLocal(p.Docroot) || filepath.Clean(p.Docroot) == "link") {
			t.Fatalf("%q gave %+v", b, *p)
		}
	})
}
