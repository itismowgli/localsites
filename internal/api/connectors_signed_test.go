package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/localsites/localsites/internal/engine"
	"github.com/localsites/localsites/internal/paths"
	"github.com/localsites/localsites/internal/secrets"
)

type fakeSigner struct {
	secrets.Store
	locked bool
}

func (f *fakeSigner) Sign(purpose string, data []byte) ([]byte, error) {
	if f.locked {
		return nil, secrets.ErrWaitingForApp
	}
	return append([]byte(purpose), bytes.ToUpper(data)...), nil // any function of the data will do
}

// Any program running as the person can write connectors.json. A list LocalSites didn't sign lets nobody in.
func TestEditedListIsNotTrusted(t *testing.T) {
	data := t.TempDir()
	start := func(f *fakeSigner) *Server { // a service start
		return &Server{E: &engine.Engine{P: paths.Paths{Data: data, Logs: t.TempDir()}, Secrets: f}}
	}
	file, sig := filepath.Join(data, "connectors.json"), filepath.Join(data, "connectors.sig")
	good := Caller{ID: "path:/opt/good", Name: "good", Path: "/opt/good"}

	s := start(&fakeSigner{})
	if !s.conn().changedAt().IsZero() {
		t.Fatal("a first start counted as a changed list")
	}
	if err := s.conn().decide(good, true); err != nil {
		t.Fatal(err)
	}
	s = start(&fakeSigner{})
	if _, ok := s.conn().get(good.ID); !ok || !s.conn().changedAt().IsZero() {
		t.Fatal("our own list wasn't read back")
	}
	ours, _ := os.ReadFile(file)
	oursSig, _ := os.ReadFile(sig)

	forged, _ := json.Marshal([]Connector{{ID: "path:/opt/evil", Name: "evil", Allowed: true, Secrets: true}})
	for name, breakIt := range map[string]func(){
		"edited":              func() { os.WriteFile(file, forged, 0o600) },
		"edited, no sig":      func() { os.WriteFile(file, forged, 0o600); os.Remove(sig) },
		"edited, empty sig":   func() { os.WriteFile(file, forged, 0o600); os.WriteFile(sig, nil, 0o600) },
		"list deleted":        func() { os.Remove(file) },
		"from an old version": func() { os.Remove(sig) },
	} {
		t.Run(name, func(t *testing.T) {
			os.WriteFile(file, ours, 0o600)
			os.WriteFile(sig, oursSig, 0o600)
			breakIt()
			s := start(&fakeSigner{})
			if l := s.conn().list(); len(l) != 0 {
				t.Fatalf("trusted: %+v", l)
			}
			if a := s.activity.list(); s.conn().changedAt().IsZero() || len(a) != 1 || !strings.Contains(a[0].Error, "changed outside LocalSites") {
				t.Fatalf("nothing said about it: %+v", a)
			}
			if s = start(&fakeSigner{}); len(s.conn().list()) != 0 || !s.conn().changedAt().IsZero() || len(s.activity.list()) != 0 {
				t.Fatal("said again at the next start")
			}
		})
	}
}

// Until the app hands over the key nobody can be checked, so nobody gets in; then the same list works.
func TestLockedListLetsNobodyIn(t *testing.T) {
	listWait = 50 * time.Millisecond
	t.Cleanup(func() { listWait = 10 * time.Second })
	f := &fakeSigner{}
	s := &Server{E: &engine.Engine{P: paths.Paths{Data: t.TempDir(), Logs: t.TempDir()}, Secrets: f}}
	who := Caller{ID: "path:/opt/good", Name: "good", Path: "/opt/good"}
	if err := s.conn().decide(who, true); err != nil {
		t.Fatal(err)
	}
	f = &fakeSigner{locked: true}
	s = &Server{E: &engine.Engine{P: s.E.P, Secrets: f}}
	if _, _, err := s.gate(who, nil); !errors.Is(err, errListLocked) {
		t.Fatalf("locked: %v", err)
	}
	if err := s.conn().decide(who, true); !errors.Is(err, secrets.ErrWaitingForApp) {
		t.Fatalf("saved without a signature: %v", err)
	}
	f.locked = false
	if _, rec, err := s.gate(who, nil); err != nil || !rec.Allowed || !s.conn().changedAt().IsZero() {
		t.Fatalf("after the key: %+v %v", rec, err)
	}
}
