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

const vaultKeyName = vaultKeyPrefix + "1"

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

func TestReadVaultKeyNeverCreates(t *testing.T) {
	kc := throwawayKeychain(t)
	if _, err := ReadVaultKey(kc); !errors.Is(err, ErrNotFound) {
		t.Fatalf("empty keychain = %v", err)
	}
	if names, _ := (nativeKC{path: kc}).Names(); len(names) != 0 {
		t.Fatalf("ReadVaultKey made %v", names)
	}
}

// Items that exist but can't be read (a damaged one stands in for another build's) must never lead to
// a new key, and a readable one beside them is used, newest first.
func TestVaultKeyItemsOrder(t *testing.T) {
	kc := throwawayKeychain(t)
	n := nativeKC{path: kc}
	if err := n.Set(vaultKeyPrefix+"5", "not hex"); err != nil {
		t.Fatal(err)
	}
	if _, created, err := LoadOrCreateVaultKey(kc); !errors.Is(err, ErrKeyLocked) || created {
		t.Fatalf("only an unreadable item = %v created=%v", err, created)
	}
	if names, _ := n.Names(); len(names) != 1 {
		t.Fatalf("a key was created beside an unreadable one: %v", names)
	}
	old := bytes.Repeat([]byte{1}, 32)
	if err := n.Set(vaultKeyPrefix+"3", hex.EncodeToString(old)); err != nil {
		t.Fatal(err)
	}
	got, err := ReadVaultKey(kc)
	if err != nil || !bytes.Equal(got, old) {
		t.Fatalf("readable one beside a damaged one: %x %v", got, err)
	}
	newer := bytes.Repeat([]byte{2}, 32)
	if err := n.Set(vaultKeyPrefix+"4", hex.EncodeToString(newer)); err != nil {
		t.Fatal(err)
	}
	if got, _ := ReadVaultKey(kc); !bytes.Equal(got, newer) {
		t.Fatal("newest readable item not preferred")
	}
}

// The handover order: the new item is added and read back first, the old one is deleted last, so a
// stop after the add leaves a readable key.
func TestAddThenDropVaultKey(t *testing.T) {
	kc := throwawayKeychain(t)
	key, _, err := LoadOrCreateVaultKey(kc)
	if err != nil {
		t.Fatal(err)
	}
	name, err := AddVaultKey(kc, key)
	if err != nil {
		t.Fatal(err)
	}
	n := nativeKC{path: kc}
	if names, _ := n.Names(); len(names) != 2 {
		t.Fatalf("after the add (as if killed here): %v", names)
	}
	if got, err := ReadVaultKey(kc); err != nil || !bytes.Equal(got, key) {
		t.Fatalf("not readable after the add: %v", err)
	}
	if err := DropOtherVaultKeys(kc, name); err != nil {
		t.Fatal(err)
	}
	names, _ := n.Names()
	if len(names) != 1 || names[0] != name {
		t.Fatalf("after the drop: %v", names)
	}
	if got, err := ReadVaultKey(kc); err != nil || !bytes.Equal(got, key) {
		t.Fatalf("key lost: %v", err)
	}
}

// AskForVaultKey never makes a key, returns the one the keychain holds, and reports Cancel as ErrAskDenied.
func TestAskForVaultKey(t *testing.T) {
	kc := throwawayKeychain(t)
	if _, err := AskForVaultKey(kc); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no key: %v, want ErrNotFound", err)
	}
	if names, _ := vaultKeyNames(nativeKC{path: kc}); len(names) != 0 {
		t.Fatal("asking made a key")
	}
	want, _, err := LoadOrCreateVaultKey(kc)
	if err != nil {
		t.Fatal(err)
	}
	got, err := AskForVaultKey(kc)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("ask = %v", err)
	}
	if err := statusError("read x", errSecUserCanceled); !errors.Is(err, ErrAskDenied) {
		t.Fatalf("cancel = %v, want ErrAskDenied", err)
	}
}
