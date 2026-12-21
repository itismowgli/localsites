package main

import (
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"

	"github.com/localsites/localsites/internal/api"
	"github.com/localsites/localsites/internal/codesign"
	"github.com/localsites/localsites/internal/handover"
	"github.com/localsites/localsites/internal/paths"
	"github.com/localsites/localsites/internal/secrets"
)

// handOverVaultKey gives the service the key to the saved passwords. Only this app can read it from the
// keychain (items are tied to the build), so the service waits for it. Runs on every (re)connect.
func (a *App) handOverVaultKey(c *api.Client) {
	if !secrets.VaultInUse() { // cert-signed builds only
		return
	}
	if sock := os.Getenv(handover.EnvSocket); sock != "" {
		os.Unsetenv(handover.EnvSocket) // set once, by the update helper; children must not inherit it
		takeHandedKey(sock)
	}
	key, created, err := secrets.LoadOrCreateVaultKey("")
	if err != nil {
		if errors.Is(err, secrets.ErrKeyLocked) {
			fmt.Fprintln(os.Stderr, "vault: the key is in the keychain but can't be read; saved passwords stay locked")
			a.setVaultState("locked") // the page explains, then UnlockVault lets macOS ask once
		} else {
			fmt.Fprintln(os.Stderr, "vault: no key:", err)
		}
		return
	}
	defer clear(key)
	a.setVaultState("")
	if _, err := c.Call("secrets.unlock", map[string]any{"key": hex.EncodeToString(key), "fresh": created}); err != nil {
		fmt.Fprintln(os.Stderr, "vault: the service didn't take the key:", err)
	}
}

// lockVault runs on a real quit: the service forgets the key.
func (a *App) lockVault() {
	if !secrets.VaultInUse() {
		return
	}
	a.mu.Lock()
	c := a.client
	a.mu.Unlock()
	if c != nil {
		_, _ = c.Call("secrets.lock", nil)
	}
}

// takeHandedKey runs after an update: the helper (the previous build) gives its key to this build, which
// saves it as its own keychain item, proves it opens the password file, says "ok", and only then deletes
// the old item(s). A stop at any step leaves a key that can still be read.
func takeHandedKey(sock string) {
	verify := func(c net.Conn) error {
		info, err := codesign.Peer(c)
		if err == nil && !info.MatchesUs {
			err = errors.New("the other program isn't signed like LocalSites")
		}
		return err
	}
	name := ""
	err := handover.Receive(sock, verify, func(key []byte) error {
		// prove it opens the password file before saving it, so a wrong key never becomes the newest item
		if err := secrets.ProveVaultKey(paths.Default().Config, key); err != nil {
			return err
		}
		n, err := secrets.AddVaultKey("", key)
		name = n
		return err
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "vault: the key wasn't handed over:", err)
		return
	}
	if err := secrets.DropOtherVaultKeys("", name); err != nil {
		fmt.Fprintln(os.Stderr, "vault: couldn't remove the old key item:", err)
	}
}

// vaultState is "" (fine), "locked" (this build can't read the key and hasn't asked yet) or "denied"
// (the person pressed Deny in macOS's prompt; nothing changed).
func (a *App) setVaultState(st string) {
	a.vaultMu.Lock()
	changed := a.vaultSt != st
	a.vaultSt = st
	a.vaultMu.Unlock()
	if changed && a.ctx != nil {
		a.emit("vault", st)
	}
}

// VaultState tells the page whether the saved passwords wait for the person's OK.
func (a *App) VaultState() string {
	a.vaultMu.Lock()
	defer a.vaultMu.Unlock()
	return a.vaultSt
}

// UnlockVault runs when the person presses the note's button: macOS asks once for their OK, then this
// build saves the key as its own item (so it won't ask again), removes the old ones and unlocks.
func (a *App) UnlockVault() error {
	key, err := secrets.AskForVaultKey("")
	if errors.Is(err, secrets.ErrAskDenied) {
		a.setVaultState("denied")
		return errors.New("macOS didn't give the OK, so your saved passwords stay locked. Nothing was changed")
	}
	if err != nil {
		return fmt.Errorf("the saved passwords couldn't be unlocked: %v", err)
	}
	defer clear(key)
	if err := secrets.ProveVaultKey(paths.Default().Config, key); err != nil {
		return fmt.Errorf("the key from the keychain doesn't open your saved passwords: %v", err)
	}
	name, err := secrets.AddVaultKey("", key)
	if err != nil {
		return fmt.Errorf("the key couldn't be saved for this version: %v", err)
	}
	if err := secrets.DropOtherVaultKeys("", name); err != nil {
		fmt.Fprintln(os.Stderr, "vault: couldn't remove the old key item:", err)
	}
	c, err := a.conn()
	if err != nil {
		return err
	}
	if _, err := c.Call("secrets.unlock", map[string]any{"key": hex.EncodeToString(key), "fresh": false}); err != nil {
		return fmt.Errorf("the service didn't take the key: %v", err)
	}
	a.setVaultState("")
	return nil
}
