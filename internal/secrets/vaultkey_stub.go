//go:build !(darwin && cgo)

package secrets

import "errors"

var ErrKeyLocked = errors.New("the vault key is in the keychain but can't be read")

// LoadOrCreateVaultKey needs the macOS keychain; other systems get their own key store later.
func LoadOrCreateVaultKey(string) ([]byte, bool, error) {
	return nil, false, errors.New("vault key: no native keychain on this system")
}
