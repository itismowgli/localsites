//go:build darwin && cgo

package secrets

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Uses only a throwaway keychain file in a short temp folder, never the login or System keychain.
func TestNativeStoreAndMoveWithThrowawayKeychain(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "lsk")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "t.keychain-db")
	if err := exec.Command("/usr/bin/security", "create-keychain", "-p", "x", path).Run(); err != nil {
		t.Skip("can't create a throwaway keychain here: ", err)
	}
	t.Cleanup(func() { exec.Command("/usr/bin/security", "delete-keychain", path).Run(); os.RemoveAll(dir) })
	newNative() // interaction off, as in the program
	n := nativeKC{path: path}
	old := keychain{path: path}

	if _, err := n.Get("db-a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing = %v", err)
	}
	val := "line1\nline2 \"q\" " + strings.Repeat("é", 3000)
	if err := n.Set("db-a", val); err != nil {
		t.Fatal(err)
	}
	if err := n.Add("db-a", "x"); !errors.Is(err, ErrExists) {
		t.Fatalf("add over existing = %v", err)
	}
	if err := n.Set("db-a", "new"); err != nil {
		t.Fatal(err)
	}
	if v, err := n.Get("db-a"); err != nil || v != "new" {
		t.Fatalf("get = %q %v", v, err)
	}
	// the security tool must not see native items (different service), and exit 44 means not found
	if _, err := old.Get("db-a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old store sees native item: %v", err)
	}
	if err := n.Delete("db-a"); err != nil || n.Delete("db-a") != nil {
		t.Fatal("delete")
	}

	// a full move from an item the security tool made
	if err := old.Set("db-b", "oldpw"); err != nil {
		t.Skip("security tool can't write the throwaway keychain here: ", err)
	}
	d := &dualStore{native: n, old: old, trusted: true, lock: fileLock(dir)}
	if v, err := d.Get("db-b"); err != nil || v != "oldpw" {
		t.Fatalf("move get = %q %v", v, err)
	}
	if _, err := old.Get("db-b"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old item still there: %v", err)
	}
	if v, _ := n.Get("db-b"); v != "oldpw" {
		t.Fatal("not saved natively")
	}
	// and back again, for switching to 1.8.x
	if err := n.Set("db-c", "second"); err != nil {
		t.Fatal(err)
	}
	if err := MoveBack(d); err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]string{"db-b": "oldpw", "db-c": "second"} {
		if v, err := old.Get(k); err != nil || v != want {
			t.Fatalf("after moving back %s = %q %v", k, v, err)
		}
	}
	if names, err := n.Names(); err != nil || len(names) != 0 {
		t.Fatalf("native items left: %v %v", names, err)
	}
	if err := d.Delete("db-b"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Get("db-b"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
}

func TestSelfTrustedFalseForTestBinary(t *testing.T) {
	// `go test` binaries are ad hoc signed or unsigned: they must stay on the security tool path
	if selfTrusted() {
		t.Fatal("an ad hoc test binary counted as signed with a fixed certificate")
	}
}
