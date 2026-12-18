package engine

import (
	"errors"
	"testing"

	"github.com/localsites/localsites/internal/addons"
	"github.com/localsites/localsites/internal/paths"
	"github.com/localsites/localsites/internal/secrets"
)

// refusingSecrets holds a password but refuses to read it (locked keychain, untrusted build).
type refusingSecrets struct{ sets int }

func (r *refusingSecrets) Get(string) (string, error) {
	return "", errors.New("keychain: refused (status -25293)")
}
func (r *refusingSecrets) Set(string, string) error { r.sets++; return nil }
func (r *refusingSecrets) Delete(string) error      { r.sets++; return nil }

// An unreadable password must never be answered with a new one: that would lock people out of their databases.
func TestUnreadablePasswordsAreNeverReplaced(t *testing.T) {
	r := &refusingSecrets{}
	e := &Engine{P: paths.Paths{Data: t.TempDir()}, Secrets: r}
	var def addons.Def
	for _, d := range addons.Catalog {
		if d.Secret {
			def = d
			break
		}
	}
	if def.ID == "" {
		t.Skip("no add-on keeps a password")
	}
	if pw := e.addonSecret(def); pw != "" {
		t.Fatalf("add-on password = %q", pw)
	}
	if _, err := e.DatabaseCredentials("shop"); err == nil || errors.Is(err, secrets.ErrNotFound) {
		t.Fatalf("credentials error = %v", err)
	}
	if _, err := e.WPAdminPassword("shop"); err == nil {
		t.Fatal("no error")
	}
	if r.sets != 0 {
		t.Fatalf("%d writes after a refused read", r.sets)
	}
}
