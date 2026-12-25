package secrets

import (
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

var (
	// ErrWaitingForApp: the vault key hasn't arrived. Not ErrNotFound: GetOrCreate must not make a new password.
	ErrWaitingForApp = errors.New("your saved passwords are locked until the LocalSites app unlocks them: open LocalSites, and if it shows a note about passwords, follow it")
	// ErrPasswordsLost: the vault file is gone though the key says it should be there.
	ErrPasswordsLost = errors.New("your saved passwords can't be found: the file that held them is missing")
)

// vaultWait is how long a request waits for the app to hand over the key.
var vaultWait = 10 * time.Second

// Unlocker is implemented by the store that waits for the app's key.
type Unlocker interface {
	Unlock(key []byte, fresh bool) error
	Lock()
}

// lockedVault is the macOS store for cert-signed builds: an encrypted file whose key only the app can read
// and hands over. Passwords still in the old keychain store move into it on first use.
type lockedVault struct {
	file string
	old  Store

	mu        sync.Mutex
	key       []byte // our copy, cleared by Lock
	v         *vault // nil while locked
	lost      bool   // unlocked as not fresh, yet the file was missing
	movedBack bool   // MoveBack ran: use the old store until this process ends
}

func newLockedVault(file string, old Store) *lockedVault { return &lockedVault{file: file, old: old} }

func (l *lockedVault) Unlock(key []byte, fresh bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.movedBack {
		return nil
	}
	s, err := NewVault(l.file, key)
	if err != nil {
		return err
	}
	clear(l.key)
	l.key = append([]byte(nil), key...)
	l.v = s.(*vault)
	_, serr := os.Stat(l.file)
	l.lost = !fresh && errors.Is(serr, os.ErrNotExist)
	return nil
}

// Locked: reading a password now would wait for the app.
func (l *lockedVault) Locked() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.v == nil && !l.movedBack
}

func (l *lockedVault) Lock() {
	l.mu.Lock()
	defer l.mu.Unlock()
	clear(l.key)
	l.key, l.v, l.lost = nil, nil, false
}

// Signer is implemented by the store whose key other programs can't read: its signature shows that LocalSites
// itself wrote something kept in the open.
type Signer interface {
	Sign(purpose string, data []byte) ([]byte, error)
}

// Sign fails at once with ErrWaitingForApp while locked. Each purpose has its own key, made from the vault's.
func (l *lockedVault) Sign(purpose string, data []byte) ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.key) == 0 {
		return nil, ErrWaitingForApp
	}
	k := hmac.New(sha256.New, l.key)
	k.Write([]byte("LocalSites signature: " + purpose))
	m := hmac.New(sha256.New, k.Sum(nil))
	m.Write(data)
	return m.Sum(nil), nil
}

// ready waits for the key; after MoveBack it returns v == nil with no error: use the old store.
func (l *lockedVault) ready() (v *vault, lost bool, err error) {
	deadline := time.Now().Add(vaultWait)
	for {
		l.mu.Lock()
		v, lost, back := l.v, l.lost, l.movedBack
		l.mu.Unlock()
		if back {
			return nil, false, nil
		}
		if v != nil {
			return v, lost, nil
		}
		if !time.Now().Before(deadline) {
			return nil, false, ErrWaitingForApp
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (l *lockedVault) Get(key string) (string, error) {
	if err := checkKey(key); err != nil {
		return "", err
	}
	v, lost, err := l.ready()
	if err != nil {
		return "", err
	}
	if v == nil {
		return l.old.Get(key)
	}
	val, err := v.Get(key)
	if !errors.Is(err, ErrNotFound) {
		return val, err
	}
	ov, err := l.old.Get(key)
	if errors.Is(err, ErrNotFound) && lost {
		return "", ErrPasswordsLost
	}
	if err != nil {
		return "", err
	}
	// Move: copy, read back, then delete the old item. Any failure leaves the old item working.
	if v.Set(key, ov) == nil {
		if back, err := v.Get(key); err == nil && back == ov {
			_ = l.old.Delete(key)
		}
	}
	return ov, nil
}

func (l *lockedVault) Set(key, value string) error {
	if err := checkKey(key); err != nil {
		return err
	}
	v, _, err := l.ready()
	if err != nil {
		return err
	}
	if v == nil {
		return l.old.Set(key, value)
	}
	if err := v.Set(key, value); err != nil {
		return err // the old item is untouched
	}
	_ = l.old.Delete(key) // the vault wins on reads anyway; this removes a stale copy
	return nil
}

func (l *lockedVault) Delete(key string) error {
	if err := checkKey(key); err != nil {
		return err
	}
	v, _, err := l.ready()
	if err != nil {
		return err
	}
	if v == nil {
		return l.old.Delete(key)
	}
	// old first: if it can't go, the vault copy stays and nothing stale can come back. Most names live
	// only in the vault once moved, so "not in the old store" is fine.
	if err := l.old.Delete(key); err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	return v.Delete(key)
}

// moveBack copies every vault entry into the old store, checks each, then empties the vault. It fails at
// once when locked. From then on this process uses the old store.
func (l *lockedVault) moveBack() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.movedBack {
		return nil
	}
	if l.v == nil {
		return ErrWaitingForApp
	}
	var names []string
	err := l.v.do(false, func(m map[string]string) error {
		for k := range m {
			names = append(names, k)
		}
		return nil
	})
	if err != nil {
		return err
	}
	for i, k := range names {
		v, err := l.v.Get(k)
		if err == nil {
			err = l.old.Set(k, v)
		}
		if err == nil {
			var back string
			if back, err = l.old.Get(k); err == nil && back != v {
				err = fmt.Errorf("keychain: %s didn't read back the same", k)
			}
		}
		if err != nil {
			for _, k := range names[:i+1] {
				_ = l.old.Delete(k)
			}
			return err
		}
	}
	for _, k := range names {
		if err := l.v.Delete(k); err != nil {
			return err // the rest stay in the vault and are found there again on the next unlock
		}
	}
	l.movedBack = true
	return nil
}

func vaultFile(dir string) string { return filepath.Join(dir, "passwords.enc") }

// ProveVaultKey checks that key opens the password file in dir. No file yet is fine: there is nothing it
// could fail to open.
func ProveVaultKey(dir string, key []byte) error {
	f := vaultFile(dir)
	if _, err := os.Stat(f); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	v, err := NewVault(f, key)
	if err != nil {
		return err
	}
	if _, err := v.Get("probe"); err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	return nil
}
