//go:build !windows

package engine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/localsites/localsites/internal/ca"
)

// fakeCertutil keeps the certificate it is given as a file in the store, like the real one keeps it in cert9.db.
const fakeCertutil = `#!/bin/sh
op=$1; while [ $# -gt 0 ]; do case $1 in -d) db=${2#sql:};; -i) ca=$2;; esac; shift; done
case $op in
  -N) : > "$db/cert9.db";;
  -A) [ ! -e "$db/readonly" ] && cp "$ca" "$db/ca";;
  -D) rm "$db/ca";;
  -L) cat "$db/ca";;
esac 2>/dev/null`

func TestBrowserStoresOnLinux(t *testing.T) {
	home, bin := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(bin, "certutil"), []byte(fakeCertutil), 0o755)
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	ca := filepath.Join(home, "root.crt")
	os.WriteFile(ca, []byte("-----BEGIN CERTIFICATE-----\nbmV3\n-----END CERTIFICATE-----\n"), 0o600)
	store := func(rel string) string {
		dir := filepath.Join(home, rel)
		os.MkdirAll(dir, 0o700)
		os.WriteFile(filepath.Join(dir, "cert9.db"), nil, 0o600)
		return dir
	}
	newChrome := store(".local/share/pki/nssdb")
	snap := store("snap/chromium/current/.local/share/pki/nssdb")
	firefox := store("snap/firefox/common/.mozilla/firefox/abc.default")
	// an earlier LocalSites CA under the same name isn't this one
	os.WriteFile(filepath.Join(firefox, "ca"), []byte("-----BEGIN CERTIFICATE-----\nb2xk\n-----END CERTIFICATE-----\n"), 0o600)

	if got := strings.Join(browsersMissingCA(home, ca), ", "); got != "Chrome and Chromium, Chromium (Snap), Firefox (Snap)" {
		t.Fatalf("missing in %q", got)
	}
	if err := trustInBrowsers(context.Background(), home, ca); err != nil {
		t.Fatal(err)
	}
	if got := browsersMissingCA(home, ca); len(got) != 0 {
		t.Fatalf("still missing in %v", got)
	}
	for _, dir := range []string{newChrome, snap} {
		if !exists(filepath.Join(dir, "ca")) {
			t.Errorf("not added to %s", dir)
		}
	}
	if exists(filepath.Join(home, ".pki")) || exists(filepath.Join(home, "snap/chromium/current/.pki")) {
		t.Error("made an old store, which hides the certificates in the new one")
	}
	for _, c := range browserChecks(home, ca, "test") {
		if c.Status != "ok" {
			t.Errorf("%+v", c)
		}
	}

	old := store(".pki/nssdb") // the browser prefers this one while it exists
	os.WriteFile(filepath.Join(old, "readonly"), nil, 0o600)
	if err := trustInBrowsers(context.Background(), home, ca); err == nil || !strings.Contains(err.Error(), "Chrome and Chromium") {
		t.Errorf("a store that can't be changed: %v", err)
	}
	if c := browserChecks(home, ca, "test")[0]; c.Status != "fail" || !strings.Contains(c.Name, "Chrome and Chromium") {
		t.Errorf("Doctor: %+v", c)
	}

	t.Setenv("PATH", t.TempDir())
	if err := trustInBrowsers(context.Background(), home, ca); err == nil || !strings.Contains(err.Error(), "libnss3-tools") {
		t.Errorf("no certutil: %v", err)
	}
	if got := browsersMissingCA(home, ca); got != nil {
		t.Errorf("no certutil: can't tell, got %v", got)
	}
}

// An empty old folder still wins in Chromium, so the certificate has to go there.
func TestChromeStoreFollowsTheFolder(t *testing.T) {
	home := t.TempDir()
	now := filepath.Join(home, ".local", "share", "pki", "nssdb")
	_ = os.MkdirAll(now, 0o700)
	_ = os.WriteFile(filepath.Join(now, "cert9.db"), nil, 0o600)
	if got := chromeStore(home); got != now {
		t.Errorf("new folder only: %s", got)
	}
	old := filepath.Join(home, ".pki", "nssdb")
	_ = os.MkdirAll(old, 0o700)
	if got := chromeStore(home); got != old {
		t.Errorf("both folders: %s", got)
	}
}

func TestNewChromeStoreForAPersonWithoutOne(t *testing.T) {
	home := t.TempDir()
	if got := chromeStore(home); got != filepath.Join(home, ".pki", "nssdb") {
		t.Fatal(got)
	}
}

// TestRealCertutil runs where certutil is installed (GitHub's Ubuntu machine).
func TestRealCertutil(t *testing.T) {
	if _, err := exec.LookPath("certutil"); err != nil {
		t.Skip("no certutil here")
	}
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, "snap", "chromium", "current"), 0o700)
	for i := 0; i < 2; i++ { // the second CA replaces the first
		c, err := ca.Load(t.TempDir(), "test")
		if err != nil {
			t.Fatal(err)
		}
		if err := trustInBrowsers(context.Background(), home, c.RootPath()); err != nil {
			t.Fatal(err)
		}
		checks := browserChecks(home, c.RootPath(), "test")
		if len(checks) != 2 || checks[0].Status != "ok" || checks[1].Status != "ok" {
			t.Fatalf("round %d: %+v", i, checks)
		}
	}
}
