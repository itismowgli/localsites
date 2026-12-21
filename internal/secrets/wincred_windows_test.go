//go:build windows

package secrets

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCredStoreRoundTrip(t *testing.T) {
	c := credStore{}
	key := "test-wincred-" + time.Now().Format("150405.000000")
	t.Cleanup(func() { _ = c.Delete(key) })
	if _, err := c.Get(key); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	if err := c.Delete(key); err != nil {
		t.Fatalf("delete missing: %v", err)
	}
	if err := c.Set(key, "p\u00e4ss w\"rd"); err != nil {
		t.Fatal(err)
	}
	if v, err := c.Get(key); err != nil || v != "p\u00e4ss w\"rd" {
		t.Fatalf("get = %q %v", v, err)
	}
	if err := c.Delete(key); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(key); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
	if err := c.Set("bad key", "x"); err == nil {
		t.Fatal("invalid key accepted")
	}
}

func TestCredStoreTooLong(t *testing.T) {
	v := strings.Repeat("sEcReT", 500)
	err := credStore{}.Set("test-wincred-long", v)
	if err == nil || strings.Contains(err.Error(), "sEcReT") {
		t.Fatalf("err = %v", err)
	}
}

func TestWinStoreMovesFileSecretsOver(t *testing.T) {
	file := &fileStore{file: filepath.Join(t.TempDir(), "secrets.json")}
	key := "test-wincred-move-" + time.Now().Format("150405.000000")
	t.Cleanup(func() { _ = credStore{}.Delete(key) })
	if err := file.Set(key, "s3cret"); err != nil {
		t.Fatal(err)
	}
	s := newWinStore(file)
	if v, err := s.Get(key); err != nil || v != "s3cret" {
		t.Fatalf("get = %q %v", v, err)
	}
	if v, _ := (credStore{}).Get(key); v != "s3cret" {
		t.Fatal("not moved into Credential Manager")
	}
	if _, err := file.Get(key); !errors.Is(err, ErrNotFound) {
		t.Fatal("still in the file after the move")
	}
}

func TestWinStoreFallsBackToFile(t *testing.T) {
	file := &fileStore{file: filepath.Join(t.TempDir(), "secrets.json")}
	l := &linuxStore{file: file, ssOpen: func() (Store, error) { return &fakeKeyring{down: true}, nil }}
	if err := l.Set("db-x", "pw"); err != nil {
		t.Fatal(err)
	}
	if v, _ := file.Get("db-x"); v != "pw" {
		t.Fatal("not in the file")
	}
}
