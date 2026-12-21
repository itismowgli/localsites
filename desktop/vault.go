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
func handOverVaultKey(c *api.Client) {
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
