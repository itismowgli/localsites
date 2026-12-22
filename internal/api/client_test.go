package api

import (
	"net"
	"net/http"
	"os"
	"testing"

	"github.com/localsites/localsites/internal/paths"
)

// An AI app keeps its connection while LocalSites updates: the new service's token must work without a new Dial.
func TestClientSurvivesARestart(t *testing.T) {
	dir, err := os.MkdirTemp("", "ls") // short: socket paths have a limit
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	p := paths.Paths{Data: dir, Run: dir}
	start := func(token string) *http.Server {
		if err := os.WriteFile(tokenPath(p), []byte(token+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.Remove(socketPath(p))
		l, err := net.Listen("unix", socketPath(p))
		if err != nil {
			t.Fatal(err)
		}
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+token {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
				return
			}
			_, _ = w.Write([]byte(`{}`))
		})}
		go func() { _ = srv.Serve(l) }()
		return srv
	}
	old := start("one")
	c, err := Dial(p)
	if err != nil {
		t.Fatal(err)
	}
	c = c.As("mcp")
	_ = old.Close()
	defer start("two").Close()
	if _, err := c.Call("methods", nil); err != nil {
		t.Fatalf("after a restart: %v", err)
	}
}
