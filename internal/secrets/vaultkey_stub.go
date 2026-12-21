//go:build !(darwin && cgo)

package secrets

import "errors"

var ErrKeyLocked = errors.New("the vault key is in the keychain but can't be read")

var ErrAskDenied = errors.New("macOS didn't give LocalSites the key")

var errNoKeychain = errors.New("vault key: no native keychain on this system")

// The vault key needs the macOS keychain; other systems get their own key store later.
func LoadOrCreateVaultKey(string) ([]byte, bool, error) { return nil, false, errNoKeychain }
func ReadVaultKey(string) ([]byte, error)               { return nil, errNoKeychain }
func AddVaultKey(string, []byte) (string, error)        { return "", errNoKeychain }
func DropOtherVaultKeys(string, string) error           { return errNoKeychain }
func AskForVaultKey(string) ([]byte, error)             { return nil, errNoKeychain }
