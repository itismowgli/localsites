//go:build darwin && cgo

package secrets

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

const vaultKeyPrefix = "vault-key-"

// ErrAskDenied: the person pressed Deny or Cancel in macOS's prompt. Nothing was changed.
var ErrAskDenied = errors.New("macOS didn't give LocalSites the key")

// ErrKeyLocked: the keychain holds the vault key but won't hand it over. Never make a new key then.
var ErrKeyLocked = errors.New("the vault key is in the keychain but can't be read")

// vaultKeyNames lists the vault-key-* items, newest first (a build can only read the items it made, so
// an update leaves a new item beside the old one until the handover is done).
func vaultKeyNames(k nativeKC) ([]string, error) {
	all, err := k.Names()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, n := range all {
		if strings.HasPrefix(n, vaultKeyPrefix) {
			out = append(out, n)
		}
	}
	num := func(n string) int64 {
		v, _ := strconv.ParseInt(strings.TrimPrefix(n, vaultKeyPrefix), 10, 64)
		return v
	}
	sort.Slice(out, func(i, j int) bool { return num(out[i]) > num(out[j]) })
	return out, nil
}

func readVaultKey(k nativeKC, name string) ([]byte, error) {
	h, err := k.Get(name)
	if err != nil {
		return nil, err
	}
	key, derr := hex.DecodeString(h)
	if derr != nil || len(key) != 32 {
		return nil, fmt.Errorf("the vault key item is damaged")
	}
	return key, nil
}

// readFirst returns the newest readable key; ErrNotFound when there are no items, ErrKeyLocked when
// there are items but none can be read.
func readFirst(k nativeKC) (key []byte, name string, err error) {
	names, err := vaultKeyNames(k)
	if err != nil {
		return nil, "", fmt.Errorf("%w: %v", ErrKeyLocked, err)
	}
	if len(names) == 0 {
		return nil, "", ErrNotFound
	}
	var last error
	for _, n := range names {
		if key, last = readVaultKey(k, n); last == nil {
			return key, n, nil
		}
	}
	return nil, "", fmt.Errorf("%w: %v", ErrKeyLocked, last)
}

// ReadVaultKey returns the vault key without ever making one (ErrNotFound when there is none; kcPath ""
// is the login keychain, only tests pass a file). It never prompts.
func ReadVaultKey(kcPath string) ([]byte, error) {
	newNative()
	key, _, err := readFirst(nativeKC{path: kcPath})
	return key, err
}

// LoadOrCreateVaultKey returns the 32-byte vault key kept as native keychain items. created is true when
// this call made the key; that only happens when no vault-key-* item exists at all, so an unreadable key
// is never replaced (that would orphan the password file).
func LoadOrCreateVaultKey(kcPath string) (key []byte, created bool, err error) {
	newNative()
	k := nativeKC{path: kcPath}
	key, _, err = readFirst(k)
	if err == nil {
		return key, false, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return nil, false, err
	}
	key = make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, false, err
	}
	// Add, not Set: if another process made one meanwhile, use theirs.
	aerr := k.Add(vaultKeyPrefix+"1", hex.EncodeToString(key))
	if aerr != nil && !errors.Is(aerr, ErrExists) {
		clear(key)
		return nil, false, aerr
	}
	clear(key)
	got, _, err := readFirst(k)
	if err != nil {
		return nil, false, fmt.Errorf("%w: %v", ErrKeyLocked, err)
	}
	return got, aerr == nil, nil // what the keychain now holds is the key, even if another process won the race
}

// AddVaultKey saves key as a new item that this build can read (the update handover) and reads it back.
// The old items stay until DropOtherVaultKeys, so a crash in between leaves a readable key.
func AddVaultKey(kcPath string, key []byte) (name string, err error) {
	newNative()
	k := nativeKC{path: kcPath}
	name = vaultKeyPrefix + strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := k.Add(name, hex.EncodeToString(key)); err != nil {
		return "", err
	}
	got, err := readVaultKey(k, name)
	if err == nil && string(got) != string(key) {
		err = errors.New("the keychain returned a different key than was saved")
	}
	clear(got)
	if err != nil {
		_ = k.Delete(name) // ours, half-made
		return "", err
	}
	return name, nil
}

// DropOtherVaultKeys deletes every vault-key-* item except keep (the ones other builds made).
func DropOtherVaultKeys(kcPath, keep string) error {
	k := nativeKC{path: kcPath}
	names, err := vaultKeyNames(k)
	if err != nil {
		return err
	}
	for _, n := range names {
		if n != keep {
			if err := k.Delete(n); err != nil {
				return err
			}
		}
	}
	return nil
}

// AskForVaultKey reads the newest vault key and lets macOS ask the person for their OK (for a build that
// didn't make the item: a manual reinstall, or a handover that failed). Only the app calls it, after its
// note has said why the prompt comes. It never makes a key.
func AskForVaultKey(kcPath string) ([]byte, error) {
	newNative()
	k := nativeKC{path: kcPath}
	names, err := vaultKeyNames(k)
	if err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return nil, ErrNotFound
	}
	var key []byte
	withPrompts(func() {
		for _, n := range names {
			if key, err = readVaultKey(k, n); err == nil || errors.Is(err, ErrAskDenied) {
				return
			}
		}
	})
	return key, err
}
