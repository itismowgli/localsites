package secrets

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// memStore stands in for the old keychain store, with a switch to make writes to it fail.
type memStore struct {
	m       map[string]string
	failSet bool
}

func (s *memStore) Get(k string) (string, error) {
	if v, ok := s.m[k]; ok {
		return v, nil
	}
	return "", ErrNotFound
}
func (s *memStore) Set(k, v string) error {
	if s.failSet {
		return errors.New("no")
	}
	s.m[k] = v
	return nil
}
func (s *memStore) Delete(k string) error { // like the keychain: a missing item is ErrNotFound
	if _, ok := s.m[k]; !ok {
		return ErrNotFound
	}
	delete(s.m, k)
	return nil
}

func testLV(t *testing.T, old map[string]string) (*lockedVault, *memStore, string) {
	t.Helper()
	vaultWait = 30 * time.Millisecond
	t.Cleanup(func() { vaultWait = 10 * time.Second })
	o := &memStore{m: old}
	file := filepath.Join(t.TempDir(), "passwords.enc")
	return newLockedVault(file, o), o, file
}

var testKey = make([]byte, 32)

func TestLockedVaultWaitsAndNeverCreates(t *testing.T) {
	l, o, _ := testLV(t, map[string]string{})
	if _, err := l.Get("a"); !errors.Is(err, ErrWaitingForApp) || errors.Is(err, ErrNotFound) {
		t.Fatalf("Get = %v", err)
	}
	if err := l.Set("a", "x"); !errors.Is(err, ErrWaitingForApp) {
		t.Fatalf("Set = %v", err)
	}
	if err := l.Delete("a"); !errors.Is(err, ErrWaitingForApp) {
		t.Fatalf("Delete = %v", err)
	}
	if _, err := GetOrCreate(l, "a", func() string { return "new" }); !errors.Is(err, ErrWaitingForApp) {
		t.Fatalf("GetOrCreate = %v", err)
	}
	if len(o.m) != 0 {
		t.Fatal("something was written while locked")
	}
}

func TestLockedVaultMovesOldItem(t *testing.T) {
	l, o, file := testLV(t, map[string]string{"a": "pw"})
	_ = l.Unlock(testKey, true)
	if v, err := l.Get("a"); err != nil || v != "pw" {
		t.Fatalf("Get = %q, %v", v, err)
	}
	if _, err := o.Get("a"); !errors.Is(err, ErrNotFound) {
		t.Fatal("old item stayed")
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal("no vault file")
	}
	if v, err := l.Get("a"); err != nil || v != "pw" {
		t.Fatalf("second Get = %q, %v", v, err)
	}
}

func TestLockedVaultFailedWriteKeepsOld(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a read-only folder can't be made with chmod on Windows")
	}
	l, o, file := testLV(t, map[string]string{"a": "pw"})
	_ = l.Unlock(testKey, true)
	_ = l.Set("z", "1") // makes the lock file
	dir := filepath.Dir(file)
	os.Chmod(dir, 0o500) // the vault can be read (empty) but not written
	defer os.Chmod(dir, 0o700)
	if v, err := l.Get("a"); err != nil || v != "pw" {
		t.Fatalf("Get = %q, %v", v, err)
	}
	if o.m["a"] != "pw" {
		t.Fatal("old item was deleted after a failed vault write")
	}
}

func TestLockedVaultLostAndFresh(t *testing.T) {
	l, _, _ := testLV(t, map[string]string{"old": "pw"})
	_ = l.Unlock(testKey, false)
	if _, err := l.Get("x"); !errors.Is(err, ErrPasswordsLost) || errors.Is(err, ErrNotFound) {
		t.Fatalf("lost Get = %v", err)
	}
	if v, err := l.Get("old"); err != nil || v != "pw" {
		t.Fatalf("old still found = %q, %v", v, err)
	}
	f, _, _ := testLV(t, map[string]string{})
	_ = f.Unlock(testKey, true)
	if _, err := f.Get("x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("fresh Get = %v", err)
	}
}

func TestLockedVaultLockWaitsAgain(t *testing.T) {
	l, _, _ := testLV(t, map[string]string{})
	_ = l.Unlock(testKey, true)
	if err := l.Set("a", "x"); err != nil {
		t.Fatal(err)
	}
	l.Lock()
	if _, err := l.Get("a"); !errors.Is(err, ErrWaitingForApp) {
		t.Fatalf("after Lock = %v", err)
	}
	_ = l.Unlock(testKey, false)
	if v, err := l.Get("a"); err != nil || v != "x" {
		t.Fatalf("after Unlock = %q, %v", v, err)
	}
}

func TestLockedVaultMoveBack(t *testing.T) {
	l, o, _ := testLV(t, map[string]string{})
	if err := MoveBack(l); !errors.Is(err, ErrWaitingForApp) {
		t.Fatalf("locked MoveBack = %v", err)
	}
	_ = l.Unlock(testKey, true)
	_ = l.Set("a", "x")
	_ = l.Set("b", "y")
	if err := MoveBack(l); err != nil {
		t.Fatal(err)
	}
	if o.m["a"] != "x" || o.m["b"] != "y" {
		t.Fatalf("old store = %v", o.m)
	}
	_ = l.Set("c", "z")
	if o.m["c"] != "z" {
		t.Fatal("later writes should go to the old store")
	}
	l.Lock()
	if v, err := l.Get("a"); err != nil || v != "x" {
		t.Fatalf("after MoveBack = %q, %v", v, err)
	}
}

// A name that lives only in the vault (moved, or saved after the move) can still be deleted.
func TestLockedVaultDeleteVaultOnly(t *testing.T) {
	l, _, _ := testLV(t, map[string]string{})
	_ = l.Unlock(testKey, true)
	if err := l.Set("a", "pw"); err != nil {
		t.Fatal(err)
	}
	if err := l.Delete("a"); err != nil {
		t.Fatalf("Delete = %v", err)
	}
	if _, err := l.Get("a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get after Delete = %v", err)
	}
}

func TestProveVaultKey(t *testing.T) {
	dir := t.TempDir()
	key := bytes.Repeat([]byte{3}, 32)
	if err := ProveVaultKey(dir, key); err != nil {
		t.Fatalf("no file: %v", err)
	}
	v, _ := NewVault(vaultFile(dir), key)
	if err := v.Set("a", "b"); err != nil {
		t.Fatal(err)
	}
	if err := ProveVaultKey(dir, key); err != nil {
		t.Fatalf("right key: %v", err)
	}
	if err := ProveVaultKey(dir, bytes.Repeat([]byte{4}, 32)); err == nil {
		t.Fatal("wrong key accepted")
	}
}

func TestSign(t *testing.T) {
	l := newLockedVault(filepath.Join(t.TempDir(), "passwords.enc"), nil)
	if _, err := l.Sign("a", nil); !errors.Is(err, ErrWaitingForApp) {
		t.Fatalf("locked: %v", err)
	}
	sig := func(key byte, purpose, data string) string {
		if err := l.Unlock(bytes.Repeat([]byte{key}, 32), true); err != nil {
			t.Fatal(err)
		}
		b, err := l.Sign(purpose, []byte(data))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	base := sig(1, "a", "x")
	if base != sig(1, "a", "x") {
		t.Fatal("not repeatable")
	}
	for _, other := range []string{sig(2, "a", "x"), sig(1, "b", "x"), sig(1, "a", "y")} {
		if other == base {
			t.Fatal("key, purpose and data must each change the signature")
		}
	}
	l.Lock()
	if _, err := l.Sign("a", nil); err == nil {
		t.Fatal("signed after Lock")
	}
}
