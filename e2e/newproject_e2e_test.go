//go:build e2e

package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/localsites/localsites/internal/engine"
	lsruntime "github.com/localsites/localsites/internal/runtime"
)

func waitJob(t *testing.T, e *engine.Engine, id string, timeout time.Duration) engine.Job {
	t.Helper()
	var j engine.Job
	for deadline := time.Now().Add(timeout); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		var err error
		if j, err = e.NewProjectStatus(id); err != nil {
			t.Fatal(err)
		}
		if j.State != "running" {
			return j
		}
	}
	t.Fatalf("job still running: %+v", j)
	return j
}

func stepState(j engine.Job, id string) string {
	for _, s := range j.Steps {
		if s.ID == id {
			return s.State
		}
	}
	return "missing"
}

func TestNewProjectFromGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	ev := setup(t)
	_, haveMySQL := lsruntime.MySQL()

	// A tiny repository (no Composer) served from a bare repository inside the sandbox
	work := filepath.Join(ev.home, "work")
	write(t, filepath.Join(work, "index.php"), `<?php echo "cloned-ok";`)
	write(t, filepath.Join(work, ".env.example"), "APP_NAME=Tiny\nAPP_URL=http://localhost\nDB_CONNECTION=sqlite\n# DB_HOST=127.0.0.1\n# DB_PORT=3306\n# DB_DATABASE=tiny\n# DB_USERNAME=root\n# DB_PASSWORD=\n")
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=T", "-c", "user.email=t@x", "-c", "init.defaultBranch=main", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git(work, "init")
	git(work, "add", ".")
	git(work, "commit", "-m", "first")
	bare := filepath.Join(ev.home, "tiny.git")
	git(ev.home, "clone", "--bare", work, bare)

	probe, err := ev.e.GitProbe(bare)
	if err != nil || !probe.OK || probe.DefaultBranch != "main" {
		t.Fatalf("probe: %+v %v", probe, err)
	}

	// refusals happen before anything starts
	os.MkdirAll(filepath.Join(ev.sites, "taken"), 0o755)
	write(t, filepath.Join(ev.sites, "taken", "x.txt"), "x")
	for name, req := range map[string]engine.NewProjectRequest{
		"not empty":  {Source: "git", GitURL: bare, Name: "taken"},
		"bad name":   {Source: "git", GitURL: bare, Name: "../evil"},
		"file url":   {Source: "git", GitURL: "file://" + bare, Name: "x1"},
		"option url": {Source: "git", GitURL: "--upload-pack=x", Name: "x2"},
		"bad folder": {Source: "folder", FolderPath: filepath.Join(ev.home, "nope")},
		"bad root":   {Source: "git", GitURL: bare, Name: "x3", RootIndex: 5},
		"no source":  {Source: "zip"},
		"bad branch": {Source: "git", GitURL: bare, Name: "x4", Branch: "-x"},
	} {
		if _, err := ev.e.NewProject(req); err == nil {
			t.Errorf("%s: should be refused", name)
		}
	}

	id, err := ev.e.NewProject(engine.NewProjectRequest{Source: "git", GitURL: bare, Branch: "main", Name: "cloned", Database: haveMySQL})
	if err != nil {
		t.Fatal(err)
	}
	j := waitJob(t, ev.e, id, 3*time.Minute)
	if j.State != "done" || j.Folder != "cloned" || j.URL != "https://cloned.test" {
		t.Fatalf("job: %+v", j)
	}
	for step, want := range map[string]string{"files": "done", "deps": "skipped", "env": "done", "key": "skipped", "migrate": "skipped", "settings": "done", "enable": "done"} {
		if got := stepState(j, step); got != want {
			t.Errorf("step %s = %s, want %s\n%+v", step, got, want, j.Steps)
		}
	}
	if !strings.Contains(j.LogTail, "clone") {
		t.Errorf("log tail has no clone line: %q", j.LogTail)
	}
	if log, err := ev.e.Log("site-install", "cloned", 50); err != nil || !strings.Contains(log, "clone") {
		t.Errorf("install log: %q %v", log, err)
	}
	s, ok := siteIn(ev.e, "cloned")
	if !ok || !s.Enabled || !s.Saved || s.Domain != "cloned.test" {
		t.Fatalf("site: %+v", s)
	}
	env, _ := os.ReadFile(filepath.Join(s.Path, ".env"))
	if !strings.Contains(string(env), "APP_URL=https://cloned.test\n") || !strings.Contains(string(env), "APP_NAME=Tiny") {
		t.Fatalf(".env = %q", env)
	}
	if haveMySQL {
		if stepState(j, "database") != "done" || s.Database != "cloned" {
			t.Errorf("database: step %s, site db %q", stepState(j, "database"), s.Database)
		}
		creds, err := ev.e.DatabaseCredentials("cloned")
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"DB_CONNECTION=mysql\n", "DB_DATABASE=cloned\n", "DB_USERNAME=" + creds.User + "\n", "DB_PASSWORD=" + creds.Password + "\n", "DB_HOST=127.0.0.1\n"} {
			if !strings.Contains(string(env), want) {
				t.Errorf(".env lacks %q:\n%s", want, strings.ReplaceAll(string(env), creds.Password, "<pw>"))
			}
		}
		if strings.Contains(j.LogTail, creds.Password) {
			t.Error("the database password reached the log")
		}
	} else if stepState(j, "database") != "skipped" {
		t.Errorf("database step = %s", stepState(j, "database"))
	}
	if code, body := ev.get("https://cloned.test/"); code != 200 || body != "cloned-ok" {
		t.Fatalf("not served: %d %q", code, body)
	}
	if err := ev.e.NewProjectRetry(id, "files"); err == nil {
		t.Fatal("retry of a step that didn't fail must be refused")
	}
	if _, err := ev.e.NewProjectStatus("nope"); err == nil {
		t.Fatal("unknown job")
	}

	// a clone that fails stops the job at that step, leaves nothing behind and can be retried
	id, err = ev.e.NewProject(engine.NewProjectRequest{Source: "git", GitURL: bare, Branch: "no-such-branch", Name: "failing"})
	if err != nil {
		t.Fatal(err)
	}
	j = waitJob(t, ev.e, id, time.Minute)
	if j.State != "failed" || stepState(j, "files") != "failed" || stepState(j, "enable") != "pending" {
		t.Fatalf("failed job: %+v", j)
	}
	if _, err := os.Stat(filepath.Join(ev.sites, "failing")); err == nil {
		t.Error("a failed clone left its folder behind")
	}
}

func TestNewProjectStarterAndFolder(t *testing.T) {
	ev := setup(t)
	for kind, file := range map[string]string{"php": "index.php", "static": "index.html"} {
		id, err := ev.e.NewProject(engine.NewProjectRequest{Source: "empty", Kind: kind, Name: "new-" + kind})
		if err != nil {
			t.Fatal(err)
		}
		j := waitJob(t, ev.e, id, time.Minute)
		if j.State != "done" || stepState(j, "database") != "skipped" || stepState(j, "enable") != "done" {
			t.Fatalf("%s: %+v", kind, j)
		}
		if _, err := os.Stat(filepath.Join(ev.sites, "new-"+kind, file)); err != nil {
			t.Fatal(err)
		}
		if code, body := ev.get("https://new-" + kind + ".test/"); code != 200 || !strings.Contains(body, "new-"+kind) {
			t.Fatalf("%s not served: %d %q", kind, code, body)
		}
	}
	if _, err := ev.e.NewProject(engine.NewProjectRequest{Source: "empty", Kind: "php", Name: "new-php"}); err == nil {
		t.Fatal("an existing, non-empty folder must be refused")
	}

	// A folder outside every projects folder: its parent becomes a projects folder
	outside := filepath.Join(ev.home, "elsewhere", "legacy")
	write(t, filepath.Join(outside, "index.php"), `<?php echo "legacy-ok";`)
	id, err := ev.e.NewProject(engine.NewProjectRequest{Source: "folder", FolderPath: outside})
	if err != nil {
		t.Fatal(err)
	}
	j := waitJob(t, ev.e, id, time.Minute)
	if j.State != "done" || j.Folder == "" || !strings.HasSuffix(j.Folder, "legacy") {
		t.Fatalf("folder job: %+v", j)
	}
	if s, ok := siteIn(ev.e, j.Folder); !ok || !s.Enabled || s.Path != outside {
		t.Fatalf("site: %+v", s)
	}
	if code, body := ev.get("https://legacy.test/"); code != 200 || body != "legacy-ok" {
		t.Fatalf("not served: %d %q", code, body)
	}
}

// Downloads WordPress (and runs Composer for Laravel): only with LOCALSITES_NET_TESTS=1.
func TestNewProjectWordPressDownload(t *testing.T) {
	if os.Getenv("LOCALSITES_NET_TESTS") != "1" {
		t.Skip("set LOCALSITES_NET_TESTS=1 to download WordPress")
	}
	ev := setup(t)
	if _, ok := lsruntime.MySQL(); !ok {
		missing(t, "MySQL 8.4 not installed")
	}
	id, err := ev.e.NewProject(engine.NewProjectRequest{Source: "empty", Kind: "wordpress", Name: "blog", WPAdmin: &engine.WPAdmin{User: "boss", Email: "boss@example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	j := waitJob(t, ev.e, id, 5*time.Minute)
	if j.State != "done" || stepState(j, "files") != "done" || stepState(j, "wpconfig") != "done" {
		t.Fatalf("%+v", j)
	}
	cfg, _ := os.ReadFile(filepath.Join(ev.sites, "blog", "wp-config.php"))
	if strings.Contains(string(cfg), "database_name_here") || strings.Contains(string(cfg), "put your unique phrase here") || !strings.Contains(string(cfg), "'blog'") {
		t.Fatalf("wp-config.php not filled in:\n%s", cfg)
	}
}

// Runs Composer (laravel/laravel) for real: only with LOCALSITES_NET_TESTS=1 and Composer on PATH.
func TestNewProjectLaravelDownload(t *testing.T) {
	if os.Getenv("LOCALSITES_NET_TESTS") != "1" {
		t.Skip("set LOCALSITES_NET_TESTS=1 to run Composer")
	}
	if _, err := exec.LookPath("composer"); err != nil {
		t.Skip("composer not installed")
	}
	ev := setup(t)
	_, haveMySQL := lsruntime.MySQL()
	id, err := ev.e.NewProject(engine.NewProjectRequest{Source: "empty", Kind: "laravel", Name: "shop", Database: haveMySQL})
	if err != nil {
		t.Fatal(err)
	}
	j := waitJob(t, ev.e, id, 10*time.Minute)
	if j.State != "done" || stepState(j, "files") != "done" || stepState(j, "key") == "failed" || stepState(j, "enable") != "done" {
		t.Fatalf("%+v", j)
	}
	if _, err := os.Stat(filepath.Join(ev.sites, "shop", "artisan")); err != nil {
		t.Fatal(err)
	}
	env, _ := os.ReadFile(filepath.Join(ev.sites, "shop", ".env"))
	if strings.Contains(string(env), "APP_KEY=\n") || !strings.Contains(string(env), "APP_KEY=base64:") {
		t.Fatalf("no app key in .env:\n%s", env)
	}
	if haveMySQL && stepState(j, "database") != "done" {
		t.Fatalf("database step: %+v", j)
	}
	if code, body := ev.get("https://shop.test/"); code != 200 || !strings.Contains(body, "Laravel") {
		t.Fatalf("not served: %d %.200q", code, body)
	}
}

// Runs create-next-app for real: only with LOCALSITES_NET_TESTS=1 and npx on PATH.
func TestNewProjectNextjsDownload(t *testing.T) {
	if os.Getenv("LOCALSITES_NET_TESTS") != "1" {
		t.Skip("set LOCALSITES_NET_TESTS=1 to run create-next-app")
	}
	if _, err := exec.LookPath("npx"); err != nil {
		t.Skip("npx not installed")
	}
	ev := setup(t)
	id, err := ev.e.NewProject(engine.NewProjectRequest{Source: "empty", Kind: "nextjs", Name: "web"})
	if err != nil {
		t.Fatal(err)
	}
	j := waitJob(t, ev.e, id, 10*time.Minute)
	if j.State != "done" || stepState(j, "files") != "done" || stepState(j, "enable") != "done" {
		t.Fatalf("%+v", j)
	}
	if _, err := os.Stat(filepath.Join(ev.sites, "web", "package.json")); err != nil {
		t.Fatal(err)
	}
	if s, ok := siteIn(ev.e, j.Folder); !ok || s.Runtime != "app" {
		t.Fatalf("site: %+v", s)
	}
}
