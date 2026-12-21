package api

import (
	"strings"
	"testing"
	"time"
)

func TestApprovals(t *testing.T) {
	notify = func(string, string) {}
	var a approvals
	run := func(decide func(id string)) error {
		done := make(chan struct{})
		res := make(chan error, 1)
		go func() { res <- a.wait("share.start", "mcp", "", []byte(`{"folder":"shop","password":"s3cret"}`), done) }()
		var list []Approval
		for i := 0; i < 100 && len(list) == 0; i++ {
			time.Sleep(10 * time.Millisecond)
			list = a.list()
		}
		if len(list) != 1 {
			t.Fatal("request not listed")
		}
		if strings.Contains(list[0].Summary, "s3cret") || !strings.Contains(list[0].Summary, "shop") {
			t.Fatalf("summary must show the request but hide passwords: %s", list[0].Summary)
		}
		if decide == nil {
			close(done)
		} else {
			decide(list[0].ID)
		}
		return <-res
	}
	if err := run(func(id string) { a.decide(id, true, false) }); err != nil {
		t.Fatalf("approved: %v", err)
	}
	if err := run(func(id string) { a.decide(id, false, false) }); err == nil || !strings.Contains(err.Error(), "denied") {
		t.Fatalf("denied: %v", err)
	}
	if err := run(nil); err == nil {
		t.Fatal("cancelled request ran")
	}
	if len(a.list()) != 0 {
		t.Fatal("finished requests must leave the queue")
	}
	if a.decide("nope", true, false) == nil {
		t.Fatal("unknown id accepted")
	}
	if !isDestructive("stop") || !isDestructive("share.start") || isDestructive("sites.list") {
		t.Fatal("destructive lookup")
	}
}

// A request arriving and ending both tell waiting clients to refresh.
func TestApprovalsSignalChanges(t *testing.T) {
	notify = func(string, string) {}
	mu := make(chan struct{}, 10)
	a := approvals{onChange: func() { mu <- struct{}{} }}
	done := make(chan struct{})
	go func() { _ = a.wait("quit", "mcp", "", nil, done) }()
	<-mu
	close(done)
	select {
	case <-mu:
	case <-time.After(2 * time.Second):
		t.Fatal("ending a request didn't signal")
	}
}

func TestCreatorNamesTheAgent(t *testing.T) {
	if creator("cli", "") != "cli" || creator("mcp", "Claude Code") != "Claude Code" {
		t.Fatal("the agent app's name wins, else the client id")
	}
	for _, m := range []string{"worktree.remove", "worktree.prune"} {
		if !isDestructive(m) {
			t.Errorf("%s must ask agents first", m)
		}
	}
	for _, m := range []string{"git.discard", "services.restart", "services.stop"} {
		if !isDestructive(m) {
			t.Errorf("%s must ask agents first", m)
		}
	}
	for _, m := range []string{"git.stash", "git.stash_pop", "git.stash_list", "git.pull", "git.diff"} {
		if isDestructive(m) {
			t.Errorf("%s must not need approval", m)
		}
	}
	for _, m := range []string{"worktree.status", "worktree.branches", "worktree.add", "worktree.reset"} {
		if isDestructive(m) {
			t.Errorf("%s must not need approval", m)
		}
	}
}

// Stopping one service takes projects offline: it asks every time, never on a pass.
func TestServicesStopNeedsApproval(t *testing.T) {
	if !needsApproval(false, "services.stop", []byte(`{"service":"apache"}`)) {
		t.Error("services.stop from an agent must wait for approval")
	}
	if grantable["services.stop"] {
		t.Error("services.stop must not be grantable")
	}
}

// Commits and pushes by agents and scripts wait for the person; the app and a typed CLI don't.
func TestGitWritesNeedApprovalFromAgents(t *testing.T) {
	for _, m := range []string{"git.push", "git.commit", "git.discard"} {
		if !needsApproval(false, m, []byte(`{"folder":"shop"}`)) {
			t.Errorf("%s from an agent must wait for approval", m)
		}
		if needsApproval(true, m, []byte(`{"folder":"shop"}`)) {
			t.Errorf("%s from the app must not ask", m)
		}
	}
	for _, m := range []string{"git.status", "git.fetch", "git.stash"} {
		if needsApproval(false, m, []byte(`{"folder":"shop"}`)) {
			t.Errorf("%s should not need approval", m)
		}
	}
}

func TestMissedApprovalIsKeptButADeniedOneIsNot(t *testing.T) {
	old := approvalWait
	approvalWait = 30 * time.Millisecond
	defer func() { approvalWait = old }()
	var kept []string
	a := &approvals{onNotice: func(string, string, string) {}, onMissed: func(title, text string) { kept = append(kept, title+" | "+text) }}
	if err := a.wait("sites.trash", "cli", "", []byte(`{"folder":"x"}`), nil); err == nil {
		t.Fatal("no answer must be an error")
	}
	if len(kept) != 1 || !strings.HasPrefix(kept[0], "Missed request from A command in the terminal: sites trash | Nobody answered") {
		t.Fatalf("kept %q", kept)
	}
	go func() {
		for len(a.list()) == 0 {
			time.Sleep(time.Millisecond)
		}
		_ = a.decide(a.list()[0].ID, false, false)
	}()
	approvalWait = time.Second
	_ = a.wait("sites.trash", "cli", "", []byte(`{"folder":"x"}`), nil)
	if len(kept) != 1 {
		t.Fatalf("a denied request is not missed: %q", kept)
	}
}
