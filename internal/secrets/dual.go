package secrets

import (
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
)

// nativeService names the items the native store makes. It differs from the `security` tool's service
// ("LocalSites") so that old and new items never share a name: the native store can then never touch an
// item that trusts /usr/bin/security (reading it would be refused or prompt), and old items stay readable
// by LocalSites 1.8.x until they are moved.
const nativeService = "LocalSites passwords"

// maxNativeValue is a sanity limit: the native API takes any bytes, but nothing here stores more than a password.
const maxNativeValue = 16384

// nativeEnabled is off until native items survive an update (see macStore); tests turn it on.
var nativeEnabled = false

// vaultEnabled switches cert-signed builds to the app-unlocked vault (lockedVault). Slice 3 (the update
// handover, so a new build can read what the old one's key item held) must land before any release.
var vaultEnabled = true

// VaultInUse: this build keeps passwords in the vault, whose key the app hands to the service.
func VaultInUse() bool { return vaultEnabled && selfTrusted() }

// ErrExists is returned by native Add when the item is already there.
var ErrExists = errors.New("secret already exists")

// nativeBackend is a keychain that only the program that made an item can read.
type nativeBackend interface {
	Store
	Add(key, value string) error // fails with ErrExists instead of replacing
	Names() ([]string, error)
}

// dualStore keeps passwords natively and moves items saved the old way (through /usr/bin/security) on first read.
//
// Order of a move, under a lock shared by the app, the service and the CLI: read new, read old, add new,
// read it back and compare, delete old through the tool that made it. Any failure stops the move and leaves
// the old item working; the next Get tries again.
//
// A program that is not signed with a fixed certificate (development builds) cannot own native items: it
// keeps using the old store and says so when it meets an item it cannot read.
type dualStore struct {
	native  nativeBackend
	old     Store
	trusted bool
	lock    func() (unlock func(), err error)

	movedBack atomic.Bool // set by MoveBack: use the old store until this process ends
}

func (d *dualStore) useNative() bool { return d.trusted && !d.movedBack.Load() }

func checkKey(key string) error {
	if !keyRe.MatchString(key) {
		return fmt.Errorf("invalid secret name %q", key)
	}
	return nil
}

var errNotOwner = errors.New("this item belongs to a signed LocalSites build, which this development build isn't trusted to read or change")

// ownedElsewhere is nil when no native item stands in the way of the old store.
func (d *dualStore) ownedElsewhere(key string) error {
	_, err := d.native.Get(key)
	switch {
	case errors.Is(err, ErrNotFound):
		return nil
	case err == nil:
		return errNotOwner
	}
	return fmt.Errorf("%w (%v)", errNotOwner, err)
}

func (d *dualStore) Get(key string) (string, error) {
	if err := checkKey(key); err != nil {
		return "", err
	}
	if !d.useNative() {
		v, err := d.old.Get(key)
		if !errors.Is(err, ErrNotFound) {
			return v, err
		}
		v, err = d.native.Get(key)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return "", fmt.Errorf("%w (%v)", errNotOwner, err)
		}
		return v, err
	}
	v, err := d.native.Get(key)
	if !errors.Is(err, ErrNotFound) {
		return v, err
	}
	unlock, err := d.lock()
	if err != nil {
		return d.old.Get(key) // can't move safely now; the old item still works
	}
	defer unlock()
	if !d.useNative() { // handed back while we waited
		return d.old.Get(key)
	}
	if v, err := d.native.Get(key); !errors.Is(err, ErrNotFound) { // another program moved it meanwhile
		return v, err
	}
	ov, err := d.old.Get(key)
	if err != nil {
		return "", err
	}
	if err := d.native.Add(key, ov); err != nil {
		if errors.Is(err, ErrExists) { // someone saved a newer value: it wins
			if v, gerr := d.native.Get(key); gerr == nil {
				return v, nil
			}
		}
		return ov, nil
	}
	if back, err := d.native.Get(key); err != nil || back != ov {
		_ = d.native.Delete(key) // a bad copy would win over the good old item on the next read
		return ov, nil
	}
	if d.old.Delete(key) != nil {
		// Left there, other programs could still read it: undo the move so the next read tries again,
		// but only when the old item is certainly still there.
		if v, err := d.old.Get(key); err == nil && v == ov {
			_ = d.native.Delete(key)
		}
	}
	return ov, nil
}

func (d *dualStore) Set(key, value string) error {
	if err := checkKey(key); err != nil {
		return err
	}
	if !d.useNative() {
		if err := d.ownedElsewhere(key); err != nil {
			return err
		}
		return d.old.Set(key, value)
	}
	if value == "" || strings.ContainsRune(value, 0) || len(value) > maxNativeValue {
		return fmt.Errorf("keychain: %s can't be saved (empty, longer than %d or containing a NUL)", key, maxNativeValue)
	}
	unlock, err := d.lock()
	if err != nil {
		return err
	}
	defer unlock()
	if !d.useNative() {
		return d.old.Set(key, value)
	}
	if err := d.native.Set(key, value); err != nil {
		return err // the old item is untouched
	}
	_ = d.old.Delete(key) // native wins on reads anyway; Delete removes any stale one
	return nil
}

func (d *dualStore) Delete(key string) error {
	if err := checkKey(key); err != nil {
		return err
	}
	if !d.useNative() {
		if err := d.ownedElsewhere(key); err != nil {
			return err
		}
		return d.old.Delete(key)
	}
	unlock, err := d.lock()
	if err != nil {
		return err
	}
	defer unlock()
	// old first: if it can't go, the new item stays and the stale old value can't come back after a retry
	if err := d.old.Delete(key); err != nil {
		return err
	}
	return d.native.Delete(key)
}

// macStore is the store for macOS programs: native for signed builds, the `security` tool otherwise.
// MoveBack hands every password back to the old store, for switching to a version before 1.9.0, which
// doesn't know the native items. From then on this process leaves them there. All are copied and checked
// before any native item goes; an error leaves every password readable here.
func MoveBack(s Store) error {
	if l, ok := s.(*lockedVault); ok {
		return l.moveBack()
	}
	d, ok := s.(*dualStore)
	if !ok || !d.trusted {
		return nil
	}
	unlock, err := d.lock()
	if err != nil {
		return err
	}
	defer unlock()
	names, err := d.native.Names()
	if err != nil {
		return err
	}
	for i, key := range names {
		v, err := d.native.Get(key)
		if err == nil {
			err = d.old.Set(key, v)
		}
		if err == nil {
			var back string
			if back, err = d.old.Get(key); err == nil && back != v {
				err = fmt.Errorf("keychain: %s didn't read back the same", key)
			}
		}
		if err != nil {
			for _, k := range names[:i+1] {
				_ = d.old.Delete(k)
			}
			return err
		}
	}
	for _, key := range names {
		if err := d.native.Delete(key); err != nil {
			return err // the ones already handed back move forward again on their next read
		}
	}
	d.movedBack.Store(true)
	return nil
}

// macStore keeps every password the 1.8 way for now. Native items can be read only by the exact build that
// made them (our certificate has no Apple team, so macOS goes by each build's fingerprint): the first update
// would lock everyone out. 1.10.0 replaces this with one app-owned key and an encrypted file (LS-322).
func macStore(dir string) Store {
	if vaultEnabled && selfTrusted() {
		return newLockedVault(vaultFile(dir), keychain{})
	}
	if !nativeEnabled {
		return keychain{}
	}
	n := newNative()
	if n == nil {
		return keychain{}
	}
	return &dualStore{native: n, old: keychain{}, trusted: selfTrusted(), lock: fileLock(dir)}
}
