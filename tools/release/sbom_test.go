package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/localsites/localsites/internal/version"
)

// The parts list comes from the program itself; this test's own program stands in for it.
func TestSBOM(t *testing.T) {
	t.Chdir("../..")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	app, out := t.TempDir(), t.TempDir()
	if err := writeSBOM(app, "test", out); err == nil {
		t.Error("made a parts list without a program")
	}
	if err := os.WriteFile(filepath.Join(app, "program"), b, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeSBOM(app, "test", out); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(out, "LocalSites-"+version.Version+"-test.sbom.json"))
	if err != nil {
		t.Fatal(err)
	}
	var s sbom
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, c := range s.Components {
		seen[c.Name] = true
		if strings.HasPrefix(c.PURL, "pkg:golang/") && c.Name != "std" && len(c.Properties) == 0 {
			t.Errorf("%s has no checksum", c.Name)
		}
	}
	for _, want := range []string{"std", "github.com/godbus/dbus/v5", "@lucasmarkes/hairline"} {
		if !seen[want] {
			t.Errorf("%s is missing from %v", want, seen)
		}
	}
}
