package api

import (
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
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

// The service dies while it holds the request: a read is sent once more, a change never runs twice.
func TestClientDroppedRequest(t *testing.T) {
	dir, err := os.MkdirTemp("", "ls")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	p := paths.Paths{Data: dir, Run: dir}
	if err := os.WriteFile(tokenPath(p), []byte("t\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", socketPath(p))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	var mu sync.Mutex
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m := strings.TrimPrefix(r.URL.Path, "/v1/")
		mu.Lock()
		seen[m]++
		first := seen[m] == 1
		mu.Unlock()
		if first && m != "methods" {
			panic(http.ErrAbortHandler)
		}
		_, _ = w.Write([]byte(`{}`))
	})}
	tries := func(m string) int { mu.Lock(); defer mu.Unlock(); return seen[m] }
	go func() { _ = srv.Serve(l) }()
	defer srv.Close()
	c, err := Dial(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Call("status", nil); err != nil || tries("status") != 2 {
		t.Errorf("status: %v after %d tries, want an answer on the second", err, tries("status"))
	}
	_, err = c.Call("db.drop", nil)
	if err == nil || !strings.Contains(err.Error(), "may or may not have gone through") || tries("db.drop") != 1 {
		t.Errorf("db.drop: %v after %d tries, want one try and a clear message", err, tries("db.drop"))
	}
	if Answered(err) {
		t.Error("a dropped request counted as the service's answer")
	}
}

func TestRepeatableOnlyReads(t *testing.T) {
	for _, name := range repeatable {
		i := slices.IndexFunc(Methods, func(m Method) bool { return m.Name == name })
		if i < 0 || Methods[i].Mutates || Methods[i].Destructive || Methods[i].Approve {
			t.Errorf("%s is unknown or changes something", name)
		}
	}
}
