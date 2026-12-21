//go:build darwin && cgo

package secrets

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func throwawayKeychain(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "lsk")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "t.keychain-db")
	pw := make([]byte, 8)
	rand.Read(pw)
	if err := exec.Command("/usr/bin/security", "create-keychain", "-p", hex.EncodeToString(pw), path).Run(); err != nil {
		os.RemoveAll(dir)
		t.Skip("can't create a throwaway keychain here: ", err)
	}
	t.Cleanup(func() { exec.Command("/usr/bin/security", "delete-keychain", path).Run(); os.RemoveAll(dir) })
	return path
}

func TestLoadOrCreateVaultKey(t *testing.T) {
	kc := throwawayKeychain(t)
	a, created, err := LoadOrCreateVaultKey(kc)
	if err != nil || len(a) != 32 {
		t.Fatalf("create = %d bytes, %v", len(a), err)
	}
	b, again, err := LoadOrCreateVaultKey(kc)
	if err != nil || !bytes.Equal(a, b) || !created || again {
		t.Fatalf("re-read differs: %v", err)
	}
	if bytes.Equal(a, make([]byte, 32)) {
		t.Fatal("all-zero key")
	}
}

// A damaged item must be an error and must stay as it is, never be replaced by a new key.
func TestLoadOrCreateVaultKeyDamagedItemKept(t *testing.T) {
	kc := throwawayKeychain(t)
	n := nativeKC{path: kc}
	if err := n.Set(vaultKeyName, "not hex"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadOrCreateVaultKey(kc); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("damaged = %v", err)
	}
	if v, _ := n.Get(vaultKeyName); v != "not hex" {
		t.Fatal("damaged item was replaced")
	}
}

// A truly unreadable item (-25293) can't be simulated without a second signed identity; a locked
// throwaway keychain exercises the same "exists but can't read" path.
func TestLoadOrCreateVaultKeyLockedKeychain(t *testing.T) {
	kc := throwawayKeychain(t)
	if _, _, err := LoadOrCreateVaultKey(kc); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("/usr/bin/security", "lock-keychain", kc).Run(); err != nil {
		t.Skip("can't lock: ", err)
	}
	if _, _, err := LoadOrCreateVaultKey(kc); !errors.Is(err, ErrKeyLocked) {
		t.Fatalf("locked = %v", err)
	}
}
