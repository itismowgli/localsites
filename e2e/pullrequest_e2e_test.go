//go:build e2e

package e2e

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/localsites/localsites/internal/api"
	"github.com/localsites/localsites/internal/config"
	"github.com/localsites/localsites/internal/engine"
	lsruntime "github.com/localsites/localsites/internal/runtime"
)

// A pull request gets its own worktree, and none of the project's secrets or a running site unless asked for.
func TestWorktreePullRequest(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	if _, ok := lsruntime.MySQL(); !ok {
		missing(t, "MySQL 8.4 not installed")
	}
	ev := setup(t)
	git := func(dir string, args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=T", "-c", "user.email=t@x", "-c", "init.defaultBranch=main", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	origin := filepath.Join(ev.home, "origin.git")
	git(ev.home, "init", "--bare", origin)
	shop := filepath.Join(ev.sites, "shop")
	write(t, filepath.Join(shop, "index.php"), `<?php echo "main";`)
	write(t, filepath.Join(shop, ".gitignore"), ".env\n")
	git(shop, "init")
	git(shop, "add", ".")
	git(shop, "commit", "-m", "first")
	// origin looks like GitHub to LocalSites; git itself is sent to the folder above
	git(shop, "remote", "add", "origin", "https://github.com/acme/shop.git")
	git(shop, "config", "url."+origin+".insteadOf", "https://github.com/acme/shop.git")
	git(shop, "push", "origin", "main")
	// the author's side: a clone that pushes to the refs GitHub keeps for pull requests
	author := filepath.Join(ev.home, "author")
	git(ev.home, "clone", origin, author)
	push := func(text, ref string, flags ...string) string {
		t.Helper()
		write(t, filepath.Join(author, "index.php"), `<?php echo "`+text+`";`)
		git(author, append([]string{"commit", "-am", text}, flags...)...)
		git(author, "push", "--force", origin, "HEAD:"+ref)
		return git(author, "rev-parse", "HEAD")
	}
	push("pr one", "refs/pull/7/head")

	creds, err := ev.e.CreateDatabase("shop")
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(shop, ".env"), "APP_URL=https://shop.test\nDB_CONNECTION=mysql\nDB_DATABASE=shop\nDB_USERNAME="+creds.User+"\nDB_PASSWORD="+creds.Password+"\n")
	ev.set("shop", engine.SitePatch{Enabled: on(), PHP: str("8.5"), DBServer: str(config.DBLocalSites), Database: str("shop"), EnvVars: &map[string]string{"API_KEY": "private"}})

	// asked for nothing: off, and none of the project's login, variables or database
	safe := engine.WorktreeAddOptions{PR: 7, NoEnv: true, NoInstall: true}
	res, err := ev.e.WorktreeAdd("shop", "", safe)
	if err != nil {
		t.Fatal(err)
	}
	pr, ok := siteIn(ev.e, "shop@pr-7")
	if !ok || res.Folder != "shop@pr-7" || pr.Enabled || pr.Branch != "pr-7" || pr.Domain != "pr-7.shop.test" || len(pr.EnvVars) != 0 || pr.Database != "" {
		t.Fatalf("res = %+v\nsite = %+v", res, pr)
	}
	if _, err := os.Stat(filepath.Join(pr.Path, ".env")); err == nil {
		t.Fatal(".env was copied")
	}
	if b, _ := os.ReadFile(filepath.Join(pr.Path, "index.php")); !strings.Contains(string(b), "pr one") {
		t.Fatalf("index.php = %s", b)
	}
	if _, body := ev.get("https://pr-7.shop.test/"); strings.Contains(body, "pr one") {
		t.Fatal("a pull request was served without being asked")
	}
	if _, body := ev.get("https://shop.test/"); body != "main" {
		t.Fatalf("the project itself: %q", body)
	}
	if steps := strings.Join(res.Log, "\n"); strings.Contains(steps, "shares the database") {
		t.Fatalf("log = %s", steps)
	}
	if _, err := ev.e.WorktreeAdd("shop", "", safe); err == nil || !strings.Contains(err.Error(), "already") {
		t.Fatalf("a second one: %v", err)
	}

	// it runs once the person switches it on
	ev.set("shop@pr-7", engine.SitePatch{Enabled: on()})
	if _, body := ev.get("https://pr-7.shop.test/"); body != "pr one" {
		t.Fatalf("switched on: %q", body)
	}
	if s, _ := siteIn(ev.e, "shop@pr-7"); len(s.EnvVars) != 0 {
		t.Fatalf("switching on brought the project's variables: %v", s.EnvVars)
	}

	// made again after the author added a commit: it moves forward
	if _, err := ev.e.WorktreeRemove("shop@pr-7", engine.WorktreeRemoveOptions{}); err != nil {
		t.Fatal(err)
	}
	two := push("pr two", "refs/pull/7/head")
	if _, err := ev.e.WorktreeAdd("shop", "", safe); err != nil {
		t.Fatal(err)
	}
	if got := git(shop, "rev-parse", "pr-7"); got != two {
		t.Fatalf("pr-7 is at %s, want %s", got, two)
	}
	if s, _ := siteIn(ev.e, "shop@pr-7"); s.Enabled {
		t.Fatal("made again, it came back switched on")
	}
	// after the author rewrote it: refused, and what was there stays
	if _, err := ev.e.WorktreeRemove("shop@pr-7", engine.WorktreeRemoveOptions{}); err != nil {
		t.Fatal(err)
	}
	push("pr rewritten", "refs/pull/7/head", "--amend")
	if _, err := ev.e.WorktreeAdd("shop", "", safe); err == nil || !strings.Contains(err.Error(), "delete the branch pr-7") {
		t.Fatalf("rewritten: %v", err)
	}
	if got := git(shop, "rev-parse", "pr-7"); got != two {
		t.Fatal("the old pr-7 was overwritten")
	}
	if _, err := os.Stat(filepath.Join(ev.sites, ".worktrees", "shop", "pr-7")); err == nil {
		t.Fatal("a refused pull request left a folder")
	}

	// everything asked for: .env, its own database, and on. The copy keeps that choice; off stays off too.
	push("pr eight", "refs/pull/8/head")
	if _, err := ev.e.WorktreeAdd("shop", "", engine.WorktreeAddOptions{PR: 8, NoInstall: true, Database: "copy", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if s, _ := siteIn(ev.e, "shop@pr-8"); !s.Enabled || s.Database != "shop_pr_8" || s.EnvVars["API_KEY"] != "private" {
		t.Fatalf("pr-8 = %+v", s)
	}
	if _, body := ev.get("https://pr-8.shop.test/"); body != "pr eight" {
		t.Fatalf("pr-8: %q", body)
	}
	push("pr nine", "refs/pull/9/head")
	if _, err := ev.e.WorktreeAdd("shop", "", engine.WorktreeAddOptions{PR: 9, NoInstall: true, Database: "copy"}); err != nil {
		t.Fatal(err)
	}
	if s, _ := siteIn(ev.e, "shop@pr-9"); s.Enabled || s.Database != "shop_pr_9" {
		t.Fatalf("copying a database switched it on: %+v", s)
	}

	for name, o := range map[string]engine.WorktreeAddOptions{"no pull request #99": {PR: 99}, "number": {PR: -1}} {
		if _, err := ev.e.WorktreeAdd("shop", "", o); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%+v: %v", o, err)
		}
	}
	if _, err := ev.e.WorktreeAdd("shop", "main", safe); err == nil {
		t.Error("a branch and a pull request together")
	}
	git(shop, "remote", "set-url", "origin", "https://gitlab.com/acme/shop.git")
	if _, err := ev.e.WorktreeAdd("shop", "", safe); err == nil || !strings.Contains(err.Error(), "GitHub") {
		t.Errorf("not GitHub: %v", err)
	}
}

// Nothing that happens later brings the project's settings back to a pull request, or switches it on.
func TestPullRequestStaysCareful(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	ev := setup(t)
	git := func(dir string, args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=T", "-c", "user.email=t@x", "-c", "init.defaultBranch=main", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	origin, shop, author := filepath.Join(ev.home, "origin.git"), filepath.Join(ev.sites, "shop"), filepath.Join(ev.home, "author")
	git(ev.home, "init", "--bare", origin)
	write(t, filepath.Join(shop, "index.php"), `<?php echo "main";`)
	git(shop, "init")
	git(shop, "add", ".")
	git(shop, "commit", "-m", "first")
	git(shop, "remote", "add", "origin", "https://github.com/acme/shop.git")
	git(shop, "config", "url."+origin+".insteadOf", "https://github.com/acme/shop.git")
	git(shop, "push", "origin", "main")
	git(ev.home, "clone", origin, author)
	write(t, filepath.Join(ev.sites, "zoo", "index.php"), `<?php echo "zoo";`)
	ev.set("shop", engine.SitePatch{Enabled: on(), PHP: str("8.5"), EnvVars: &map[string]string{"API_KEY": "private"}})
	// the pull request brings a settings file of its own
	// (it starts from a commit the project has on another branch than the one checked out)
	git(author, "commit", "--allow-empty", "-m", "newer")
	git(author, "push", origin, "HEAD:newer")
	git(shop, "fetch", "origin", "newer:newer")
	write(t, filepath.Join(author, "index.php"), `<?php echo "pr";`)
	write(t, filepath.Join(author, "localsites.yaml"), "domain: zoo.test\ndatabase: shop\n")
	git(author, "add", ".")
	git(author, "commit", "-m", "pr")
	git(author, "push", origin, "HEAD:refs/pull/7/head")

	careful := engine.WorktreeAddOptions{PR: 7, NoEnv: true, NoInstall: true}
	check := func(when, id string, enabled bool) {
		t.Helper()
		ev.e.Apply()
		s, ok := siteIn(ev.e, id)
		if !ok || s.PullRequest != 7 || s.Enabled != enabled || len(s.EnvVars) != 0 || s.Database != "" || !strings.HasPrefix(s.Domain, "pr-7.") {
			t.Fatalf("%s: listed %v pr %d on %v env %v db %q at %s", when, ok, s.PullRequest, s.Enabled, s.EnvVars, s.Database, s.Domain)
		}
	}
	// asked for several times at once: one is made, and it keeps its entry
	for i := 0; i < 5; i++ {
		var wg sync.WaitGroup
		for k := 0; k < 4; k++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if k == 3 {
					_, _ = ev.e.WorktreePrune("shop")
					return
				}
				_, _ = ev.e.WorktreeAdd("shop", "", careful)
			}()
		}
		wg.Wait()
		check("made at once", "shop@pr-7", false)
		if _, err := ev.e.WorktreeRemove("shop@pr-7", engine.WorktreeRemoveOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	if s, _ := siteIn(ev.e, "zoo"); s.Domain != "zoo.test" {
		t.Fatalf("another project's address became %s", s.Domain)
	}

	// the branch that is left can't be opened as if it were the project's own
	if _, err := ev.e.WorktreeAdd("shop", "pr-7", engine.WorktreeAddOptions{NoInstall: true}); err == nil || !strings.Contains(err.Error(), "#7") {
		t.Fatalf("the leftover branch: %v", err)
	}
	for _, o := range [][2]string{{"PR-7", ""}, {"mine", "pr-7"}, {"mine", "PR-7"}} { // a Mac's disk takes PR-7 for pr-7
		if _, err := ev.e.WorktreeAdd("shop", o[0], engine.WorktreeAddOptions{NoInstall: true, Base: o[1]}); err == nil || !strings.Contains(err.Error(), "#7") {
			t.Fatalf("%v: %v", o, err)
		}
	}
	if _, err := ev.e.WorktreeAdd("shop", "", careful); err != nil {
		t.Fatal(err)
	}
	pr, _ := siteIn(ev.e, "shop@pr-7")

	// what an agent does with it, or with its commits, needs approval; the rest of the project is as before
	sha := git(pr.Path, "rev-parse", "HEAD")
	for want, calls := range map[bool][][]string{
		true:  {{"shop@pr-7"}, {"shop", "pr-7"}, {"shop", sha}},
		false: {{"shop"}, {"shop", "main"}, {"shop", "topic"}, {"shop", "newer"}, {"zoo"}},
	} {
		for _, c := range calls {
			if got := ev.e.PullRequestCode(c[0], c[1:]...); got != want {
				t.Errorf("%v is a pull request's code: %v", c, got)
			}
		}
	}

	srv := &api.Server{E: ev.e, Identify: api.NoGate}
	if err := srv.Listen(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	c, err := api.Dial(ev.e.P)
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range []struct {
		method string
		params map[string]any
	}{
		{"sites.update", map[string]any{"folder": "shop@pr-7", "enabled": true}},
		{"worktree.reset", map[string]any{"folder": "shop@pr-7"}},
		{"worktree.add", map[string]any{"folder": "shop", "branch": "mine", "base": sha}},
		{"git.checkout", map[string]any{"folder": "shop", "name": "pr-7"}},
	} {
		done := make(chan error, 1)
		go func() { _, err := c.As("mcp").Call(call.method, call.params); done <- err }()
		var list []api.Approval
		for i := 0; i < 100 && len(list) == 0; i++ {
			raw, _ := c.As("app").Call("approvals.list", nil)
			_ = json.Unmarshal(raw, &list)
			time.Sleep(20 * time.Millisecond)
		}
		if len(list) != 1 {
			t.Fatalf("%s %v by an agent didn't ask: %v", call.method, call.params, <-done)
		}
		_, _ = c.As("app").Call("approvals.decide", map[string]any{"id": list[0].ID, "approve": false})
		if err := <-done; err == nil || !strings.Contains(err.Error(), "denied") {
			t.Fatalf("%s: %v", call.method, err)
		}
	}
	check("after an agent tried", "shop@pr-7", false)

	ev.set("shop@pr-7", engine.SitePatch{EnvVars: &map[string]string{"MINE": "1"}}) // a variable of its own
	if _, err := ev.e.WorktreeReset("shop@pr-7", ""); err != nil {
		t.Fatal(err)
	}
	check("reset", "shop@pr-7", false)
	ev.set("shop@pr-7", engine.SitePatch{Enabled: on()})
	check("switched on", "shop@pr-7", true)
	if _, body := ev.get("https://pr-7.shop.test/"); body != "pr" {
		t.Fatalf("switched on: %q", body)
	}

	// the person's own commit on top: opened again as it was, nothing lost
	write(t, filepath.Join(pr.Path, "mine.txt"), "mine")
	git(pr.Path, "add", ".")
	git(pr.Path, "commit", "-m", "mine")
	mine := git(pr.Path, "rev-parse", "HEAD")
	if _, err := ev.e.WorktreeRemove("shop@pr-7", engine.WorktreeRemoveOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := ev.e.WorktreeAdd("shop", "", careful); err != nil {
		t.Fatalf("with a commit of one's own: %v", err)
	}
	if got := git(pr.Path, "rev-parse", "HEAD"); got != mine {
		t.Fatal("the person's commit is gone")
	}

	// renaming the project changes the worktree's id: its entry, its mark and git's link go along
	ev.set("shop@pr-7", engine.SitePatch{Enabled: on(), EnvVars: &map[string]string{"MINE": "1"}})
	if _, err := ev.e.RenameSite("shop", "store"); err != nil {
		t.Fatal(err)
	}
	ev.e.Apply()
	s, ok := siteIn(ev.e, "store@pr-7")
	if !ok || s.PullRequest != 7 || !s.Enabled || s.EnvVars["MINE"] != "1" || s.EnvVars["API_KEY"] != "" || s.Domain != "pr-7.store.test" || !ev.e.PullRequestCode("store@pr-7") {
		t.Fatalf("renamed: %v %+v", ok, s.Site)
	}
	if got := git(pr.Path, "rev-parse", "HEAD"); got != mine {
		t.Fatal("git lost the worktree when the project was renamed")
	}
	// its saved entry lost: off again
	if err := ev.e.Store.Update(func(c *config.Config) error { delete(c.Sites, "store@pr-7"); return nil }); err != nil {
		t.Fatal(err)
	}
	check("entry lost", "store@pr-7", false)
}
