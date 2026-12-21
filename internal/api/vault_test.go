package api

import (
	"encoding/hex"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/localsites/localsites/internal/engine"
	"github.com/localsites/localsites/internal/paths"
	"github.com/localsites/localsites/internal/secrets"
)

type fakeUnlocker struct {
	secrets.Store
	key    []byte
	locked bool
}

func (f *fakeUnlocker) Unlock(k []byte, fresh bool) error {
	f.key = append([]byte(nil), k...)
	return nil
}
func (f *fakeUnlocker) Lock() { f.locked = true }

// Only the proven app may hand over or take back the key, and the key never reaches the activity list.
func TestSecretsUnlockIsAppOnly(t *testing.T) {
	fu := &fakeUnlocker{}
	s := &Server{E: &engine.Engine{P: paths.Paths{Logs: t.TempDir()}, Secrets: fu}, token: "tok"}
	hexKey := strings.Repeat("ab", 32)
	for _, client := range []string{"mcp", "cli", "cli-script", "unproven-app", "app", ""} {
		for _, m := range []string{"secrets.unlock", "secrets.lock"} {
			r := httptest.NewRequest("POST", "/v1/"+m, strings.NewReader(`{"key":"`+hexKey+`","fresh":true}`))
			r.SetPathValue("method", m)
			r.Header.Set("Authorization", "Bearer tok")
			r.Header.Set("X-LocalSites-Client", client)
			w := httptest.NewRecorder()
			s.handle(w, r) // no connection context: never proven; dev builds can't prove the app either
			if w.Code == 200 || strings.Contains(w.Body.String(), hexKey) {
				t.Errorf("%q %s: %d %s", client, m, w.Code, w.Body.String())
			}
		}
	}
	if fu.key != nil || fu.locked {
		t.Fatal("a refused call reached the store")
	}
	for _, a := range s.activity.list() {
		if strings.Contains(a.Summary, hexKey) || strings.Contains(a.Error, hexKey) {
			t.Fatalf("key in activity: %+v", a)
		}
	}
}

func TestVaultCall(t *testing.T) {
	fu := &fakeUnlocker{}
	s := &Server{E: &engine.Engine{Secrets: fu}}
	if _, err := s.vaultCall("secrets.unlock", []byte(`{"key":"`+strings.Repeat("ab", 32)+`","fresh":true}`)); err != nil {
		t.Fatal(err)
	}
	if hex.EncodeToString(fu.key) != strings.Repeat("ab", 32) {
		t.Fatalf("key = %x", fu.key)
	}
	if _, err := s.vaultCall("secrets.unlock", []byte(`{"key":"zz"}`)); err == nil {
		t.Fatal("bad key accepted")
	}
	if _, err := s.vaultCall("secrets.lock", nil); err != nil || !fu.locked {
		t.Fatal("not locked")
	}
}
