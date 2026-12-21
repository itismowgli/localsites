package daemon

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/localsites/localsites/internal/codesign"
)

func TestCheckPeer(t *testing.T) {
	app := filepath.Join(t.TempDir(), "LocalSites.app")
	os.MkdirAll(filepath.Join(app, "Contents", "MacOS"), 0o755)
	exe := filepath.Join(app, "Contents", "MacOS", "LocalSites")
	os.WriteFile(exe, nil, 0o755)
	other := t.TempDir()
	good := codesign.Info{MatchesUs: true, CDHash: "aa", Path: app}
	for _, c := range []struct {
		name string
		info codesign.Info
		fail bool
	}{
		{"installed app folder", good, false},
		{"its main executable", codesign.Info{MatchesUs: true, CDHash: "aa", Path: exe}, false},
		{"wrong build", codesign.Info{MatchesUs: true, CDHash: "bb", Path: app}, true},
		{"other signer", codesign.Info{CDHash: "aa", Path: app}, true},
		{"wrong place", codesign.Info{MatchesUs: true, CDHash: "aa", Path: other}, true},
		{"no path", codesign.Info{MatchesUs: true, CDHash: "aa"}, true},
	} {
		if err := checkPeer(c.info, "aa", app); (err != nil) != c.fail {
			t.Errorf("%s: err = %v", c.name, err)
		}
	}
	if checkPeer(good, "", app) == nil {
		t.Error("no recorded hash must refuse")
	}
}
