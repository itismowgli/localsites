package main

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os"

	"github.com/localsites/localsites/internal/api"
	"github.com/localsites/localsites/internal/secrets"
)

// handOverVaultKey gives the service the key to the saved passwords. Only this app can read it from the
// keychain (items are tied to the build), so the service waits for it. Runs on every (re)connect.
func handOverVaultKey(c *api.Client) {
	if !secrets.VaultInUse() { // cert-signed builds only
		return
	}
	key, created, err := secrets.LoadOrCreateVaultKey("")
	if err != nil {
		if errors.Is(err, secrets.ErrKeyLocked) {
			fmt.Fprintln(os.Stderr, "vault: the key is in the keychain but can't be read; saved passwords stay locked")
		} else {
			fmt.Fprintln(os.Stderr, "vault: no key:", err)
		}
		return
	}
	defer clear(key)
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
