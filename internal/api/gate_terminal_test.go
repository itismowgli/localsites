package api

import (
	"strings"
	"testing"
	"time"
)

func TestGateWithoutAppRefusesAtOnce(t *testing.T) {
	s := gateServer(t)
	if !terminalAnswers {
		t.Skip("this system asks in the app only")
	}
	s.appSeen.Store(0)
	start := time.Now()
	_, _, err := s.gate(unknownProg, nil)
	if err == nil || !strings.Contains(err.Error(), "localsites connections allow") || time.Since(start) > time.Second {
		t.Fatalf("not refused at once with the terminal hint: %v", err)
	}
	if l := s.conn().waitList(); len(l) != 1 || l[0].ID != unknownProg.ID {
		t.Fatalf("waiting list: %v", l)
	}
	if _, _, err := s.gate(Caller{ID: "unknown:x", Name: "x"}, nil); err == nil || len(s.conn().waitList()) != 1 {
		t.Errorf("an unknown program is refused and not listed: %v", err)
	}
}

func TestGateWithAppAsksInIt(t *testing.T) {
	s := gateServer(t)
	if !terminalAnswers {
		t.Skip("this system asks in the app only")
	}
	go func() { // asks from the test goroutine's side: no Fatal here
		for len(s.pending.list()) == 0 {
			time.Sleep(5 * time.Millisecond)
		}
		_ = s.pending.decide(s.pending.list()[0].ID, true, false)
	}()
	if _, _, err := s.gate(unknownProg, nil); err != nil {
		t.Fatalf("allowed in the app, still refused: %v", err)
	}
	if len(s.conn().waitList()) != 0 {
		t.Error("answered program still waiting")
	}
}

func TestTerminalAnswer(t *testing.T) {
	for _, c := range []struct {
		client, method string
		proven, want   bool
	}{
		{"cli", "connections.waiting", true, true},
		{"cli", "connections.answer", true, true},
		{"cli", "connections.answer", false, false},
		{"app", "connections.answer", true, false},
		{"mcp", "connections.waiting", true, false},
		{"cli", "sites.list", true, false},
	} {
		if got := terminalAnswer(c.client, c.proven, c.method); got != c.want && terminalAnswers {
			t.Errorf("%+v: %v", c, got)
		}
	}
	if terminalAnswer("cli", true, "connections.answer") != terminalAnswers {
		t.Error("the Mac must not take terminal answers")
	}
}

func TestAppPresent(t *testing.T) {
	s := &Server{}
	if s.appPresent() {
		t.Error("present before any call")
	}
	s.appSeen.Store(time.Now().Add(-2 * time.Minute).UnixNano())
	if s.appPresent() {
		t.Error("present after two minutes")
	}
	s.appSeen.Store(time.Now().UnixNano())
	if !s.appPresent() {
		t.Error("absent right after a call")
	}
}
