//go:build unix

package update

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/localsites/localsites/internal/codesign"
)

func TestCheckStaged(t *testing.T) {
	ok := codesign.Info{MatchesUs: true, CDHash: "aa"}
	cases := []struct {
		name   string
		info   codesign.Info
		staged string
		p      Plan
		fail   bool
	}{
		{"newer", ok, "1.9.2", Plan{}, false},
		{"same", ok, "1.9.1", Plan{}, false},
		{"older without rollback", ok, "1.9.0", Plan{}, true},
		{"other signer", codesign.Info{CDHash: "aa"}, "1.9.2", Plan{}, true},
		{"rollback to the recorded build", ok, "1.9.0", Plan{Rollback: true, WantHash: "aa"}, false},
		{"rollback to another build", ok, "1.9.0", Plan{Rollback: true, WantHash: "bb"}, true},
		{"rollback with nothing recorded", ok, "1.9.0", Plan{Rollback: true}, true},
	}
	for _, c := range cases {
		if err := checkStaged(c.info, "1.9.1", c.staged, c.p); (err != nil) != c.fail {
			t.Errorf("%s: err = %v", c.name, err)
		}
	}
}

func TestPipePlanOnlyFromAPipe(t *testing.T) {
	f, _ := os.Create(filepath.Join(t.TempDir(), "in"))
	f.WriteString(`{"handover":true}`)
	f.Seek(0, 0)
	if _, ok := pipePlan(f); ok {
		t.Fatal("a plan from a file was taken as coming from the parent")
	}
	r, w, _ := os.Pipe()
	w.WriteString(`{"handover":true,"want_hash":"x"}`)
	w.Close()
	if p, ok := pipePlan(r); !ok || !p.Handover || p.WantHash != "x" {
		t.Fatalf("pipe plan = %+v %v", p, ok)
	}
}

// The plan file the helper trusts carries no handover switch; only stdin does.
func TestSpawnKeepsHandoverOutOfTheFile(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "stdin.json")
	exe := filepath.Join(dir, "helper.sh")
	os.WriteFile(exe, []byte("#!/bin/sh\ncp \"$2\" "+filepath.Join(dir, "file.json")+"\ncat > "+out+"\n"), 0o700)
	if err := Spawn(exe, Plan{Dir: dir, To: "/a.app", From: "/b.app", Handover: true, Rollback: true, WantHash: "h"}); err != nil {
		t.Fatal(err)
	}
	var viaPipe, viaFile Plan
	for i := 0; i < 100; i++ {
		b, _ := os.ReadFile(out)
		if json.Unmarshal(b, &viaPipe) == nil && viaPipe.To != "" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "file.json"))
	if err := json.Unmarshal(b, &viaFile); err != nil || viaFile.Handover || viaFile.Rollback || viaFile.WantHash != "" || strings.Contains(string(b), "handover") {
		t.Fatalf("plan file = %s", b)
	}
	if !viaPipe.Handover || !viaPipe.Rollback || viaPipe.WantHash != "h" {
		t.Fatalf("stdin plan = %+v", viaPipe)
	}
}
