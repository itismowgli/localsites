package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/localsites/localsites/internal/engine"
	"github.com/localsites/localsites/internal/paths"
)

func gateServer(t *testing.T) *Server {
	t.Helper()
	if !gateOS || !askInApp { // Windows asks in a terminal: see gate_windows_test.go
		t.Skip("the gate is off, or asks somewhere else, on this system")
	}
	s := &Server{E: &engine.Engine{P: paths.Paths{Logs: t.TempDir(), Data: t.TempDir()}}, token: "tok"}
	s.pending.onNotice = func(string, string, string) {}
	s.appSeen.Store(time.Now().UnixNano()) // the app is open: the question is asked in it
	return s
}

func gatedCall(s *Server, who Caller, client, method, body string) (int, string) {
	r := httptest.NewRequest("POST", "/call/"+method, strings.NewReader(body))
	r = r.WithContext(context.WithValue(r.Context(), callerKey{}, who))
	r.SetPathValue("method", method)
	r.Header.Set("Authorization", "Bearer tok")
	r.Header.Set("X-LocalSites-Client", client)
	w := httptest.NewRecorder()
	s.handle(w, r)
	return w.Code, w.Body.String()
}

// answer waits for the one pending request and decides it.
func answer(t *testing.T, s *Server, approve bool) Approval {
	t.Helper()
	for i := 0; i < 400; i++ {
		if l := s.pending.list(); len(l) > 0 {
			if err := s.pending.decide(l[0].ID, approve, false); err != nil {
				t.Fatal(err)
			}
			return l[0]
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("nothing asked")
	return Approval{}
}

var unknownProg = Caller{ID: "path:/opt/tool", Name: "tool", Path: "/opt/tool"}

func TestGateAsksOnceForManyCalls(t *testing.T) {
	s := gateServer(t)
	var wg sync.WaitGroup
	codes := make([]int, 5)
	for i := range codes {
		wg.Add(1)
		go func(i int) { defer wg.Done(); codes[i], _ = gatedCall(s, unknownProg, "mcp", "approvals.grants", `{}`) }(i)
	}
	time.Sleep(100 * time.Millisecond)
	if n := len(s.pending.list()); n != 1 {
		t.Fatalf("%d cards for one program", n)
	}
	ap := answer(t, s, true)
	if ap.Method != "connections.allow" || ap.Agent != "tool" || ap.Grantable || !strings.Contains(ap.Summary, `"not verified"`) {
		t.Errorf("card = %+v", ap)
	}
	wg.Wait()
	for _, c := range codes {
		if c != 200 {
			t.Errorf("call refused after approval: %v", codes)
		}
	}
	// later calls don't ask, and nothing is waiting
	if code, out := gatedCall(s, unknownProg, "mcp", "approvals.grants", `{}`); code != 200 || len(s.pending.list()) != 0 {
		t.Errorf("asked again: %d %s", code, out)
	}
	rec, _ := s.conn().get(unknownProg.ID)
	if !rec.Allowed || rec.Secrets {
		t.Errorf("record = %+v", rec)
	}
}

func TestGateDeny(t *testing.T) {
	s := gateServer(t)
	res := make(chan string, 1)
	go func() { _, out := gatedCall(s, unknownProg, "mcp", "approvals.grants", `{}`); res <- out }()
	answer(t, s, false)
	if out := <-res; !strings.Contains(out, "doesn't allow tool") {
		t.Errorf("out = %s", out)
	}
	start := time.Now()
	if code, out := gatedCall(s, unknownProg, "mcp", "approvals.grants", `{}`); code == 200 || !strings.Contains(out, "Settings → Connections") || time.Since(start) > time.Second {
		t.Errorf("denied program not refused at once: %d %s", code, out)
	}
}

func TestGateNeverStopsTheApp(t *testing.T) {
	s := gateServer(t)
	if canProveApp() {
		t.Skip("the app is proven by signature here")
	}
	if code, _ := gatedCall(s, unknownProg, "app", "approvals.grants", `{}`); code != 200 || len(s.pending.list()) != 0 {
		t.Errorf("the app was gated: %d", code)
	}
}

func TestSensitiveNeedsSecretsPermission(t *testing.T) {
	s := gateServer(t)
	if err := s.conn().decide(unknownProg, true); err != nil {
		t.Fatal(err)
	}
	res := make(chan int, 1)
	go func() { c, _ := gatedCall(s, unknownProg, "mcp", "db.credentials", `{"name":"x"}`); res <- c }()
	if ap := answer(t, s, false); ap.Method != "db.credentials" || ap.Agent != "tool (not verified)" || !ap.Named {
		t.Errorf("card = %+v", ap)
	}
	if c := <-res; c == 200 {
		t.Error("secrets handed over after a denial")
	}
	yes := true
	if err := s.conn().update(unknownProg.ID, nil, &yes, nil); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { _ = recover() }()
		gatedCall(s, unknownProg, "mcp", "db.credentials", `{"name":"x"}`)
	}() // no engine here: getting past the gate is enough
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Error("asked although secrets are allowed")
	}
	if len(s.pending.list()) != 0 {
		t.Error("a card is waiting")
	}
}

func TestConnectorsArePersonOnly(t *testing.T) {
	s := gateServer(t)
	_ = s.conn().decide(unknownProg, true)
	for _, m := range []string{"connectors.list", "connectors.update", "connectors.remove", "connections.allow"} {
		if code, out := gatedCall(s, unknownProg, "mcp", m, `{"id":"path:/opt/tool","allowed":true}`); code == 200 {
			t.Errorf("%s allowed for a program: %s", m, out)
		}
	}
	if rec, _ := s.conn().get(unknownProg.ID); !rec.Allowed {
		t.Error("changed")
	}
	if !canProveApp() { // development builds: the app is who it says it is
		code, out := gatedCall(s, unknownProg, "app", "connectors.list", `{}`)
		if code != 200 || !strings.Contains(out, "path:/opt/tool") {
			t.Errorf("app can't list: %d %s", code, out)
		}
	}
}

func TestOnlyLookRefusesEveryChange(t *testing.T) {
	s := gateServer(t)
	_ = s.conn().decide(unknownProg, true)
	yes, no := true, false
	if err := s.conn().update(unknownProg.ID, nil, nil, &yes); err != nil {
		t.Fatal(err)
	}
	for _, m := range Methods {
		if !m.Mutates && m.Name != "open" && m.Name != "db.open_in" {
			continue
		}
		if code, out := gatedCall(s, unknownProg, "mcp", m.Name, `{"look":false}`); code == 200 || !strings.Contains(out, "may only look") {
			t.Errorf("%s: %d %s", m.Name, code, out)
		}
	}
	if n := len(s.pending.list()); n != 0 {
		t.Errorf("%d requests wait for an answer", n)
	}
	if code, out := gatedCall(s, unknownProg, "mcp", "approvals.grants", `{}`); code != 200 {
		t.Errorf("may not look: %s", out)
	}
	if rec, _ := s.conn().get(unknownProg.ID); !rec.Look {
		t.Error("the program changed its own right")
	}
	_ = s.conn().update(unknownProg.ID, nil, nil, &no)
	if _, out := gatedCall(s, unknownProg, "mcp", "domains.switch", `{}`); strings.Contains(out, "may only look") {
		t.Error("still refused after the person allowed changes")
	}
}

func TestDomainsSwitchIsPersonOnly(t *testing.T) {
	s := gateServer(t)
	_ = s.conn().decide(unknownProg, true)
	for _, client := range []string{"mcp", "cli-script"} {
		if code, out := gatedCall(s, unknownProg, client, "domains.switch", `{"to":"localsites"}`); code == 200 || !strings.Contains(out, "only the person") {
			t.Errorf("%s: %d %s", client, code, out)
		}
	}
}

func TestConnectorStore(t *testing.T) {
	dir := t.TempDir()
	c := &connectors{file: filepath.Join(dir, "connectors.json")}
	if err := c.decide(unknownProg, true); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(c.file)
	if err != nil || (runtime.GOOS != "windows" && st.Mode().Perm() != 0o600) { // Windows has no mode bits; the gate is off there
		t.Fatalf("file: %v %v", st, err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".connectors.*")); len(left) != 0 {
		t.Errorf("temp files left: %v", left)
	}
	c.touch(unknownProg.ID)
	first, _ := c.get(unknownProg.ID)
	c.touch(unknownProg.ID)
	if again, _ := c.get(unknownProg.ID); !again.LastUsed.Equal(first.LastUsed) {
		t.Error("last used rewritten within a minute")
	}
	// a new process reads it back
	c2 := &connectors{file: c.file}
	b, _ := json.Marshal(c2.list())
	if !strings.Contains(string(b), "path:/opt/tool") {
		t.Errorf("not saved: %s", b)
	}
	if err := c2.remove(unknownProg.ID); err != nil || c2.remove(unknownProg.ID) == nil {
		t.Error("remove")
	}
	_ = c2.decide(unknownProg, true)
	_ = c2.decide(Caller{ID: "path:/opt/other", Name: "other"}, false)
	if err := c2.reset(); err != nil || len(c2.list()) != 0 || len((&connectors{file: c.file}).list()) != 0 {
		t.Error("reset forgets every program, on disk too")
	}
}

// A program whose parents can't be followed can't be told apart from any other such program, so allowing
// one must never let the next one in.
func TestUnknownProgramsAskEveryTime(t *testing.T) {
	s := gateServer(t)
	for _, approve := range []bool{true, false, true} {
		res := make(chan int, 1)
		go func() { code, _ := gatedCall(s, orphanCaller, "mcp", "approvals.grants", `{}`); res <- code }()
		answer(t, s, approve)
		if code := <-res; (code == 200) != approve {
			t.Errorf("approve=%v: %d", approve, code)
		}
	}
	if l := s.conn().list(); len(l) != 0 {
		t.Errorf("an unknown program was remembered: %+v", l)
	}
}

func TestAnsweredTellsRefusalFromNoService(t *testing.T) {
	if Answered(&notResponding{errors.New("x")}) || Answered(fmt.Errorf("wrapped: %w", &notResponding{errors.New("x")})) || Answered(nil) {
		t.Error("no answer counted as an answer")
	}
	if !Answered(errors.New("LocalSites doesn't allow Python")) {
		t.Error("a refusal wasn't counted as the service's answer")
	}
	// a real client against a missing socket gets "no answer"
	_, err := Dial(paths.Paths{Data: t.TempDir(), Run: t.TempDir()})
	if Answered(err) {
		t.Errorf("missing service counted as an answer: %v", err)
	}
}

// Every client (the app included) asks "methods" before it says who it is: that must never wait at the gate,
// or the app's start waits on a card about itself.
func TestMethodsNeverWaitsAtTheGate(t *testing.T) {
	s := gateServer(t)
	for _, who := range []Caller{unknownProg, orphanCaller} {
		start := time.Now()
		if code, out := gatedCall(s, who, "", "methods", `{}`); code != 200 || time.Since(start) > time.Second || len(s.pending.list()) != 0 {
			t.Errorf("%s: %d %.80s after %v", who.ID, code, out, time.Since(start))
		}
	}
}

// "php" in a terminal runs our own helper, which asks which PHP the folder uses. Whatever runs php (an editor,
// a cron job, Valet) must not wait for an answer in the app; the same program asking anything else still does.
func TestPHPHelperNeverWaitsAtTheGate(t *testing.T) {
	s := gateServer(t)
	call := func(method string, own bool) (int, string) {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		r := httptest.NewRequest("POST", "/call/"+method, strings.NewReader(`{"dir":"relative"}`)) // refused by the method itself
		r = r.WithContext(context.WithValue(context.WithValue(ctx, peerKey{}, own), callerKey{}, orphanCaller))
		r.SetPathValue("method", method)
		r.Header.Set("Authorization", "Bearer tok")
		w := httptest.NewRecorder()
		s.handle(w, r)
		return w.Code, w.Body.String()
	}
	if _, out := call("sites.which_php", true); !strings.Contains(out, "absolute path") {
		t.Errorf("our helper waited at the gate: %s", out)
	}
	if _, out := call("sites.which_php", false); strings.Contains(out, "absolute path") {
		t.Error("another program got past the gate")
	}
	if _, out := call("sites.list", true); !strings.Contains(out, "error") {
		t.Errorf("our helper's program got more than the PHP question: %s", out)
	}
}
