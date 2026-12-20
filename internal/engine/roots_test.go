package engine

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/localsites/localsites/internal/config"
)

// A projects folder that isn't there now (never made, or on a drive that isn't connected) must not stop
// the person from adding another one. A new folder still has to exist.
func TestAddFolderWhileAnotherIsMissing(t *testing.T) {
	t.Setenv("LOCALSITES_HOME", t.TempDir())
	t.Setenv("LOCALSITES_SECRETS", "file")
	t.Setenv("LOCALSITES_NO_BREW", "1")
	e, err := New()
	if err != nil {
		t.Fatal(err)
	}
	missing := config.Root{Path: filepath.Join(t.TempDir(), "unplugged"), Label: "drive"}
	if err := e.Store.Update(func(c *config.Config) error {
		c.Settings.SitesRoot, c.Settings.Roots = missing.Path, []config.Root{missing}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	refused := func(added string) bool {
		no := "no-such-mode" // always refused, so nothing is saved or started
		_, err := e.UpdateSettings(SettingsPatch{ReportMode: &no, Roots: &[]config.Root{missing, {Path: added, Label: "new"}}})
		return strings.Contains(err.Error(), "roots.")
	}
	if refused(t.TempDir()) {
		t.Error("adding a folder was refused because another one is missing")
	}
	if !refused(filepath.Join(t.TempDir(), "typo")) {
		t.Error("a new folder that doesn't exist was accepted")
	}
}
