package secrets

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

func testVault(t *testing.T, key byte) (Store, string) {
	t.Helper()
	f := filepath.Join(t.TempDir(), "passwords.enc")
	return mustVault(t, f, key), f
}

func mustVault(t *testing.T, f string, key byte) Store {
	t.Helper()
	v, err := NewVault(f, bytes.Repeat([]byte{key}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestVaultRoundTripOverwriteDelete(t *testing.T) {
	v, f := testVault(t, 1)
	if _, err := v.Get("a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("empty = %v", err)
	}
	if err := v.Set("a", "secret one"); err != nil {
		t.Fatal(err)
	}
	if err := v.Set("a", "two"); err != nil {
		t.Fatal(err)
	}
	if got, err := v.Get("a"); err != nil || got != "two" {
		t.Fatalf("get = %q %v", got, err)
	}
	if st, _ := os.Stat(f); runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 { // Windows has no Unix modes
		t.Fatalf("mode %v", st.Mode())
	}
	if raw, _ := os.ReadFile(f); bytes.Contains(raw, []byte("two")) {
		t.Fatal("plaintext in file")
	}
	if err := v.Delete("a"); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Get("a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete = %v", err)
	}
	if err := v.Set("bad name", "x"); err == nil {
		t.Fatal("bad name accepted")
	}
}

func TestVaultFreshNonceEachWrite(t *testing.T) {
	v, f := testVault(t, 1)
	v.Set("a", "x")
	one, _ := os.ReadFile(f)
	v.Set("a", "x")
	two, _ := os.ReadFile(f)
	if bytes.Equal(one, two) || bytes.Equal(one[4:16], two[4:16]) {
		t.Fatal("nonce reused")
	}
}

func TestVaultBadFilesAreErrors(t *testing.T) {
	v, f := testVault(t, 1)
	v.Set("a", "x")
	good, _ := os.ReadFile(f)
	for name, mod := range map[string]func() []byte{
		"flip body":   func() []byte { b := bytes.Clone(good); b[len(b)-1] ^= 1; return b },
		"flip header": func() []byte { b := bytes.Clone(good); b[3] ^= 1; return b },
		"flip nonce":  func() []byte { b := bytes.Clone(good); b[6] ^= 1; return b },
		"truncated":   func() []byte { return good[:len(good)-3] },
		"tiny":        func() []byte { return good[:5] },
		"empty":       func() []byte { return nil },
	} {
		os.WriteFile(f, mod(), 0o600)
		if _, err := v.Get("a"); err == nil || errors.Is(err, ErrNotFound) {
			t.Fatalf("%s: err = %v", name, err)
		}
		if err := v.Set("b", "y"); err == nil {
			t.Fatalf("%s: Set over a bad file succeeded", name)
		}
	}
	os.WriteFile(f, good, 0o600)
	if _, err := mustVault(t, f, 2).Get("a"); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("wrong key = %v", err)
	}
	if _, err := NewVault(f, make([]byte, 16)); err == nil {
		t.Fatal("short key accepted")
	}
}

func TestVaultConcurrentWriters(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no lock between processes on Windows yet (the vault isn't used there)")
	}
	v, f := testVault(t, 1)
	other := mustVault(t, f, 1) // a second handle, like another process
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s := v
			if i%2 == 1 {
				s = other
			}
			if err := s.Set(fmt.Sprintf("k%d", i), fmt.Sprint(i)); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	for i := 0; i < 20; i++ {
		if got, err := v.Get(fmt.Sprintf("k%d", i)); err != nil || got != fmt.Sprint(i) {
			t.Fatalf("k%d = %q %v", i, got, err)
		}
	}
}
