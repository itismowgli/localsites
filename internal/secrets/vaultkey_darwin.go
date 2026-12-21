//go:build darwin && cgo

package secrets

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
)

const vaultKeyName = "vault-key-1"

// ErrKeyLocked: the keychain holds the vault key but won't hand it over. Never make a new key then.
var ErrKeyLocked = errors.New("the vault key is in the keychain but can't be read")

// LoadOrCreateVaultKey returns the 32-byte vault key kept as one native keychain item (kcPath "" is the
// login keychain; only tests pass a file). It never prompts.
func LoadOrCreateVaultKey(kcPath string) ([]byte, error) {
	newNative()
	k := nativeKC{path: kcPath}
	read := func() ([]byte, error) {
		h, err := k.Get(vaultKeyName)
		if err != nil {
			return nil, err
		}
		key, derr := hex.DecodeString(h)
		if derr != nil || len(key) != 32 {
			return nil, fmt.Errorf("the vault key item is damaged")
		}
		return key, nil
	}
	key, err := read()
	if err == nil {
		return key, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return nil, fmt.Errorf("%w: %v", ErrKeyLocked, err)
	}
	key = make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	// Add, not Set: if another process made one meanwhile, use theirs.
	if err := k.Add(vaultKeyName, hex.EncodeToString(key)); err != nil && !errors.Is(err, ErrExists) {
		clear(key)
		return nil, err
	}
	got, err := read()
	if err != nil {
		clear(key)
		return nil, fmt.Errorf("%w: %v", ErrKeyLocked, err)
	}
	clear(key)
	return got, nil // what the keychain now holds is the key, even if another process won the race
}
