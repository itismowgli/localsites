//go:build windows

package api

import (
	"encoding/json"
	"net"
	"os"
	"strings"
	"testing"

	"github.com/localsites/localsites/internal/engine"
	"github.com/localsites/localsites/internal/paths"
)

// The question is asked in a terminal: a real service over the real socket, the gate on.
func TestWindowsGateTerminalQuestion(t *testing.T) {
	if !gateOS || askInApp {
		t.Fatal("on Windows the gate is on and asks in a terminal")
	}
	run, err := os.MkdirTemp("", "ls")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(run)
	s := &Server{E: &engine.Engine{P: paths.Paths{Run: run, Logs: t.TempDir(), Data: t.TempDir()}},
		// the test process is its own program, so name another one for the gate
		Identify: func(net.Conn) Caller {
			return Caller{ID: "path:C:\\tools\\agent.exe", Name: "agent", Path: `C:\tools\agent.exe`}
		}}
	if err := s.Listen(); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c, err := Dial(s.E.P)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := c.As("mcp").Call("approvals.grants", nil); err == nil || !strings.Contains(err.Error(), "localsites connections allow") {
		t.Fatalf("unknown program not turned away with the question: %v", err)
	}
	// a program saying "app" is no more trusted than any other
	if _, err := c.As("app").Call("connections.waiting", nil); err == nil {
		t.Error("a caller claiming to be the app was trusted")
	}
	b, err := c.As("cli").Call("connections.waiting", nil) // from this very program: proven
	if err != nil {
		t.Fatal(err)
	}
	var list []waiter
	_ = json.Unmarshal(b, &list)
	if len(list) != 1 || list[0].Name != "agent" {
		t.Fatalf("waiting list: %s", b)
	}
	if _, err := c.As("cli").Call("connections.answer", map[string]any{"id": list[0].ID, "allow": true}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.As("mcp").Call("approvals.grants", nil); err != nil {
		t.Errorf("allowed program still refused: %v", err)
	}
	if _, err := c.As("mcp").Call("connections.answer", map[string]any{"id": "x", "allow": true}); err == nil {
		t.Error("a program answered its own question")
	}
}
