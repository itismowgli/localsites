//go:build e2e

package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/localsites/localsites/internal/config"
	"github.com/localsites/localsites/internal/engine"
	lsruntime "github.com/localsites/localsites/internal/runtime"
)

func TestWorktreeSites(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	ev := setup(t)
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=T", "-c", "user.email=t@x", "-c", "init.defaultBranch=main", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	shop := filepath.Join(ev.sites, "shop")
	write(t, filepath.Join(shop, "public", "index.php"), `<?php echo "shop";`)
	write(t, filepath.Join(shop, ".env"), "APP_URL=https://shop.test\n")
	write(t, filepath.Join(shop, ".gitignore"), ".env\n")
	git(shop, "init")
	git(shop, "add", "public", ".gitignore")
	git(shop, "commit", "-m", "first")
	ev.set("shop", engine.SitePatch{Enabled: on(), PHP: str("8.5"), Docroot: str("public")})

	// A worktree made with plain git, outside every projects folder
	outside := filepath.Join(ev.home, "elsewhere", "hotfix")
	git(shop, "worktree", "add", "-b", "hotfix", outside)
	if s, ok := siteIn(ev.e, "shop@hotfix"); !ok || s.WorktreeOf != "shop" || s.Domain != "hotfix.shop.test" || s.Branch != "hotfix" {
		t.Fatalf("outside worktree: %+v", s)
	}

	added, err := ev.e.WorktreeAdd("shop", "feature/x", engine.WorktreeAddOptions{CreatedBy: "cli"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(added.Log, "\n"), "https://feature-x.shop.test") || added.Folder != "shop@feature-x" || added.URL != "https://feature-x.shop.test" {
		t.Fatalf("result = %+v", added)
	}
	s, ok := siteIn(ev.e, "shop@feature-x")
	if !ok || s.CreatedBy != "cli" || s.Domain != "feature-x.shop.test" || s.PHP != "8.5" || s.Docroot != "public" || !s.Enabled || s.WorktreeOf != "shop" {
		t.Fatalf("worktree site: %+v", s)
	}
	if b, _ := os.ReadFile(filepath.Join(s.Path, ".env")); string(b) != "APP_URL=https://feature-x.shop.test\n" {
		t.Fatalf(".env = %q", b)
	}
	if _, body := ev.get("https://feature-x.shop.test/"); body != "shop" {
		t.Fatalf("worktree not served: %q", body)
	}
	// Switching a project on ends with a "running" notice that opens the site
	ev.e.SiteReady("shop")
	found := false
	for i := 0; i < 50 && !found; i++ {
		for _, n := range ev.e.Notices().Notices {
			found = found || (n.Kind == "site" && n.Title == "shop is running" && n.Open == "site:shop" && n.Text == "https://shop.test")
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !found {
		t.Fatalf("no running notice: %+v", ev.e.Notices().Notices)
	}
	var order []string
	for _, x := range ev.e.Sites() {
		order = append(order, x.Folder)
	}
	if i := indexOf(order, "shop"); i < 0 || i+1 >= len(order) || !strings.HasPrefix(order[i+1], "shop@") {
		t.Fatalf("worktrees must follow their project: %v", order)
	}
	if _, err := ev.e.HideSite("shop@feature-x"); err == nil {
		t.Fatal("hiding a worktree must be refused")
	}
	if _, err := ev.e.RenameSite("shop@feature-x", "other"); err == nil {
		t.Fatal("renaming a worktree must be refused")
	}

	if _, err := ev.e.WorktreeRemove("shop@feature-x", engine.WorktreeRemoveOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, ok := siteIn(ev.e, "shop@feature-x"); ok {
		t.Fatal("removed worktree still listed")
	}
	if _, err := os.Stat(s.Path); err == nil {
		t.Fatal("worktree folder still there")
	}
	if _, err := os.Stat(filepath.Join(ev.sites, ".worktrees")); err == nil {
		t.Fatal("empty .worktrees folder left behind")
	}
	if code, _ := ev.get("https://feature-x.shop.test/"); code != 404 {
		t.Fatalf("removed worktree still served: %d", code)
	}
	if _, err := ev.e.WorktreeRemove("shop", engine.WorktreeRemoveOptions{}); err == nil {
		t.Fatal("a project is not a worktree")
	}
}

func indexOf(l []string, s string) int {
	for i, x := range l {
		if x == s {
			return i
		}
	}
	return -1
}

// status, branches, add with a database copy, remove with branch and database, prune and reset
func TestWorktreeWorkflow(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	if _, ok := lsruntime.MySQL(); !ok {
		missing(t, "MySQL 8.4 not installed")
	}
	ev := setup(t)
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=T", "-c", "user.email=t@x", "-c", "init.defaultBranch=main", "-c", "commit.gpgsign=false"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return string(out)
	}
	origin := filepath.Join(ev.home, "origin.git")
	git(ev.home, "init", "--bare", origin)
	shop := filepath.Join(ev.sites, "shop")
	write(t, filepath.Join(shop, "public", "index.php"), `<?php echo "shop";`)
	write(t, filepath.Join(shop, ".gitignore"), ".env\n")
	git(shop, "init")
	git(shop, "add", "public", ".gitignore")
	git(shop, "commit", "-m", "first")
	git(shop, "remote", "add", "origin", origin)
	git(shop, "push", "origin", "main")
	git(shop, "branch", "feature-x")
	git(shop, "push", "origin", "feature-x")
	git(shop, "branch", "-D", "feature-x")
	git(shop, "fetch", "origin")

	creds, err := ev.e.CreateDatabase("shop")
	if err != nil {
		t.Fatal(err)
	}
	admin := ev.adminDB(t)
	defer admin.Close()
	for _, q := range []string{"CREATE TABLE shop.products (id INT PRIMARY KEY, name VARCHAR(50))", "INSERT INTO shop.products VALUES (1,'Fuse'),(2,'Socket')"} {
		if _, err := admin.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	write(t, filepath.Join(shop, ".env"), "APP_URL=https://shop.test\nDB_CONNECTION=mysql\nDB_DATABASE=shop\nDB_USERNAME="+creds.User+"\nDB_PASSWORD="+creds.Password+"\n")
	ev.set("shop", engine.SitePatch{Enabled: on(), PHP: str("8.5"), Docroot: str("public"), DBServer: str(config.DBLocalSites), Database: str("shop")})

	// branches (a remote one, from a bare origin)
	br, err := ev.e.WorktreeBranches("shop")
	if err != nil {
		t.Fatal(err)
	}
	if br["current"] != "main" {
		t.Fatalf("branches = %+v", br)
	}
	var sawRemote bool
	for _, b := range br["branches"].([]engine.WorktreeBranch) {
		if b.Remote && b.Name == "feature-x" && b.Ref == "origin/feature-x" && !b.HasLocal && b.Worktree == "" {
			sawRemote = true
		}
		if b.Remote && b.Name == "HEAD" {
			t.Fatalf("origin/HEAD listed: %+v", b)
		}
	}
	if !sawRemote {
		t.Fatalf("remote branch missing: %+v", br["branches"])
	}

	// add: a new branch, no database copy, nothing installed
	if _, err := ev.e.WorktreeAdd("shop", "work", engine.WorktreeAddOptions{NoInstall: true, CreatedBy: "app"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ev.e.WorktreeAdd("shop", "tidy", engine.WorktreeAddOptions{NoEnv: true, NoInstall: true}); err != nil {
		t.Fatal(err)
	}
	work, _ := siteIn(ev.e, "shop@work")
	write(t, filepath.Join(work.Path, "public", "new.php"), "<?php // new")
	git(work.Path, "add", "public/new.php")
	git(work.Path, "commit", "-m", "work")
	write(t, filepath.Join(work.Path, "scratch.txt"), "x")
	write(t, filepath.Join(shop, "public", "other.php"), "<?php // main moved on")
	git(shop, "add", "public/other.php")
	git(shop, "commit", "-m", "main moved")

	st, err := ev.e.WorktreeStatus("shop@work") // asking about a worktree reports its project's
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]engine.WorktreeState{}
	for _, w := range st {
		by[w.ID] = w
	}
	w := by["shop@work"]
	if w.Branch != "work" || w.Base != "main" || w.Ahead != 1 || w.Behind != 1 || w.Dirty != 1 || len(w.DirtyFiles) != 1 || w.DirtyFiles[0] != "scratch.txt" ||
		w.Merged || w.Unpushed != -1 || w.CreatedBy != "app" || w.Missing || w.LastCommit == "" || w.Domain != "work.shop.test" || !w.Enabled || w.Error != "" {
		t.Fatalf("work status = %+v", w)
	}
	if w := by["shop@tidy"]; w.Ahead != 0 || w.Behind != 1 || w.Dirty != 0 || !w.Merged || w.CreatedBy != "" || len(w.DirtyFiles) != 0 || w.DirtyFiles == nil {
		t.Fatalf("tidy status = %+v", w)
	}
	// a dirty tree is refused, and a branch that isn't merged is kept
	if _, err := ev.e.WorktreeRemove("shop@work", engine.WorktreeRemoveOptions{DeleteBranch: true}); err == nil {
		t.Fatal("removed a worktree with uncommitted changes")
	}
	log, err := ev.e.WorktreeRemove("shop@work", engine.WorktreeRemoveOptions{Force: true})
	if err != nil {
		t.Fatal(err)
	}
	_ = log
	if out := git(shop, "branch", "--list", "work"); !strings.Contains(out, "work") {
		t.Fatal("the branch went too")
	}

	// add from a remote ref, with a copy of the database
	res, err := ev.e.WorktreeAdd("shop", "origin/feature-x", engine.WorktreeAddOptions{Database: "copy", NoInstall: true, CreatedBy: "Claude Code"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Folder != "shop@feature-x" {
		t.Fatalf("result = %+v", res)
	}
	steps := map[string]engine.WorktreeStep{}
	for _, s := range res.Steps {
		steps[s.Step] = s
	}
	if !steps["worktree"].OK || !steps["env"].OK || !steps["database"].OK || steps["install"].OK {
		t.Fatalf("steps = %+v", res.Steps)
	}
	if !strings.Contains(strings.Join(res.Log, "\n"), "Copied database shop to shop_feature_x") {
		t.Fatalf("log = %q", res.Log)
	}
	fx, ok := siteIn(ev.e, "shop@feature-x")
	if !ok || fx.Branch != "feature-x" || fx.CreatedBy != "Claude Code" || fx.WorktreeDBCopy != "shop_feature_x" || fx.Database != "shop_feature_x" || fx.Saved {
		t.Fatalf("worktree site = %+v", fx)
	}
	if up := strings.TrimSpace(git(fx.Path, "rev-parse", "--abbrev-ref", "@{upstream}")); up != "origin/feature-x" {
		t.Fatalf("upstream = %q", up)
	}
	envText, _ := os.ReadFile(filepath.Join(fx.Path, ".env"))
	if !strings.Contains(string(envText), "DB_DATABASE=shop_feature_x\n") || !strings.Contains(string(envText), "APP_URL=https://feature-x.shop.test") || strings.Contains(string(envText), "DB_USERNAME="+creds.User+"\n") {
		t.Fatalf(".env = %q", envText)
	}
	if n := count(t, ev, "SELECT COUNT(*) FROM shop_feature_x.products"); n != 2 {
		t.Fatalf("copied rows = %d", n)
	}
	if b, _ := os.ReadFile(filepath.Join(shop, ".env")); !strings.Contains(string(b), "DB_DATABASE=shop\n") {
		t.Fatalf("the project's .env changed: %q", b)
	}
	st, _ = ev.e.WorktreeStatus("shop")
	for _, w := range st {
		if w.ID == "shop@feature-x" && (w.Unpushed != 0 || w.CreatedBy != "Claude Code") {
			t.Fatalf("feature-x status = %+v", w)
		}
	}
	br, _ = ev.e.WorktreeBranches("shop")
	for _, b := range br["branches"].([]engine.WorktreeBranch) {
		if b.Name == "feature-x" && b.Worktree != "shop@feature-x" {
			t.Fatalf("branch without its worktree: %+v", b)
		}
	}

	// switching a worktree off and on saves its settings but is not an override of the project's
	if err := ev.e.UpdateSite("shop@feature-x", engine.SitePatch{Enabled: new(bool)}); err != nil {
		t.Fatal(err)
	}
	if fx, _ = siteIn(ev.e, "shop@feature-x"); fx.Overridden || fx.Enabled {
		t.Fatalf("switched off: overridden=%v enabled=%v", fx.Overridden, fx.Enabled)
	}
	if ready, err := ev.e.WaitSiteServed("shop@feature-x", time.Second); err != nil || ready {
		t.Fatalf("a switched-off worktree is never ready: %v %v", ready, err)
	}
	if err := ev.e.UpdateSite("shop@feature-x", engine.SitePatch{Enabled: on()}); err != nil {
		t.Fatal(err)
	}
	if fx, _ = siteIn(ev.e, "shop@feature-x"); fx.Overridden || !fx.Enabled {
		t.Fatalf("switched on again: overridden=%v enabled=%v", fx.Overridden, fx.Enabled)
	}
	if ready, err := ev.e.WaitSiteServed("shop@feature-x", 20*time.Second); err != nil || !ready {
		t.Fatalf("a switched-on worktree answers: %v %v", ready, err)
	}

	// reset: its own settings go, the notes stay
	if err := ev.e.UpdateSite("shop@feature-x", engine.SitePatch{EnvVars: &map[string]string{"A": "b"}}); err != nil {
		t.Fatal(err)
	}
	if fx, _ = siteIn(ev.e, "shop@feature-x"); !fx.Saved || !fx.Overridden || fx.EnvVars["A"] != "b" {
		t.Fatalf("saved settings: %+v", fx)
	}
	if err := ev.e.UpdateSite("shop@feature-x", engine.SitePatch{Enabled: new(bool)}); err != nil { // the UI's switch-off cascade
		t.Fatal(err)
	}
	if fx, _ = siteIn(ev.e, "shop@feature-x"); fx.Enabled || fx.URL != "" {
		t.Fatalf("a worktree can be switched off by itself: %+v", fx)
	}
	// per field: the PHP version is overridden on its own; the env override stays, the address keeps following the project
	if err := ev.e.UpdateSite("shop@feature-x", engine.SitePatch{PHP: str("8.4")}); err != nil {
		t.Skipf("PHP 8.4 isn't installed: %v", err)
	}
	if fx, _ = siteIn(ev.e, "shop@feature-x"); fx.PHP != "8.4" || fx.EnvVars["A"] != "b" || !fx.PerField || strings.Join(fx.Overrides, ",") != "php,env_vars" {
		t.Fatalf("per-field overrides: %+v", fx)
	}
	ev.set("shop", engine.SitePatch{Docroot: str("")}) // the project changes something the worktree doesn't override
	if _, err := ev.e.WorktreeReset("shop@feature-x", "php"); err != nil {
		t.Fatal(err)
	}
	if fx, _ = siteIn(ev.e, "shop@feature-x"); fx.PHP != "8.5" || fx.EnvVars["A"] != "b" || !fx.Overridden || strings.Join(fx.Overrides, ",") != "env_vars" {
		t.Fatalf("after clearing one field: %+v", fx)
	}
	if _, err := ev.e.WorktreeReset("shop@feature-x", "bogus"); err == nil {
		t.Fatal("an unknown field must be refused")
	}
	if _, err := ev.e.WorktreeReset("shop@feature-x", "env_vars"); err != nil {
		t.Fatal(err)
	}
	if fx, _ = siteIn(ev.e, "shop@feature-x"); fx.Overridden || fx.EnvVars["A"] != "" || !fx.Saved {
		t.Fatalf("no overrides left: %+v", fx)
	}
	if _, err := ev.e.WorktreeReset("shop@feature-x", ""); err != nil {
		t.Fatal(err)
	}
	if fx, _ = siteIn(ev.e, "shop@feature-x"); fx.Overridden || fx.Enabled || fx.EnvVars["A"] != "" || fx.CreatedBy != "Claude Code" || fx.WorktreeDBCopy != "shop_feature_x" || fx.Database != "shop_feature_x" {
		t.Fatalf("after reset: %+v", fx)
	}

	// remove with the branch and the copied database
	log, err = ev.e.WorktreeRemove("shop@feature-x", engine.WorktreeRemoveOptions{DeleteBranch: true, DeleteDatabase: true})
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(log, "\n")
	if !strings.Contains(all, "Deleted the branch feature-x") || !strings.Contains(all, "Deleted shop_feature_x") {
		t.Fatalf("log = %q", log)
	}
	if out := git(shop, "branch", "--list", "feature-x"); strings.TrimSpace(out) != "" {
		t.Fatalf("branch still there: %q", out)
	}
	if n := count(t, ev, "SELECT COUNT(*) FROM information_schema.schemata WHERE schema_name='shop_feature_x'"); n != 0 {
		t.Fatal("copied database still there")
	}
	if n := count(t, ev, "SELECT COUNT(*) FROM information_schema.schemata WHERE schema_name='shop'"); n != 1 {
		t.Fatal("the project's own database is gone")
	}
	if bs, err := ev.e.Backups("shop_feature_x"); err != nil || len(bs) == 0 {
		t.Fatalf("no backup of the deleted database: %v %v", bs, err)
	}
	var rows int
	if err := admin.QueryRow("SELECT COUNT(*) FROM shop.products").Scan(&rows); err != nil || rows != 2 {
		t.Fatalf("shop rows = %d %v", rows, err)
	}

	// prune: a worktree folder deleted by hand
	if _, err := ev.e.WorktreeAdd("shop", "gone", engine.WorktreeAddOptions{NoInstall: true, CreatedBy: "cli"}); err != nil {
		t.Fatal(err)
	}
	g, _ := siteIn(ev.e, "shop@gone")
	if err := os.RemoveAll(g.Path); err != nil {
		t.Fatal(err)
	}
	st, _ = ev.e.WorktreeStatus("shop")
	var missing bool
	for _, w := range st {
		missing = missing || w.ID == "shop@gone" && w.Missing && w.Branch == "gone"
	}
	if !missing {
		t.Fatalf("status = %+v", st)
	}
	if ev.e.Store.Get().Sites["shop@gone"] == nil {
		t.Fatal("expected a saved note for the worktree")
	}
	if _, err := ev.e.WorktreePrune("shop"); err != nil {
		t.Fatal(err)
	}
	if ev.e.Store.Get().Sites["shop@gone"] != nil {
		t.Fatal("saved settings of a deleted worktree kept")
	}
	if out := git(shop, "worktree", "list", "--porcelain"); strings.Contains(out, "/gone\n") {
		t.Fatalf("git still lists it: %s", out)
	}
	for _, w := range func() []engine.WorktreeState { x, _ := ev.e.WorktreeStatus("shop"); return x }() {
		if w.ID == "shop@gone" {
			t.Fatal("pruned worktree still in status")
		}
	}
}

// A PostgreSQL project: the copy has the rows, works with the project's own login, and is the one deleted.
func TestWorktreePostgresCopy(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	psql := brewPath("opt/postgresql@17/bin/psql")
	if _, err := os.Stat(psql); err != nil {
		t.Skip("PostgreSQL not installed")
	}
	ev := setup(t)
	enabled, port := true, freePort(t)
	if err := ev.e.SetAddon("postgres", engine.AddonPatch{Enabled: &enabled, Port: &port}); err != nil {
		t.Fatal(err)
	}
	ev.e.Apply()
	if _, err := ev.e.PGCreate("shop"); err != nil {
		t.Fatal(err)
	}
	sql := func(user, db, q string) (string, error) {
		cmd := exec.Command(psql, "--host="+filepath.Join(ev.e.P.Data, "addons", "postgres"), fmt.Sprintf("--port=%d", port),
			"--username="+user, "--dbname="+db, "--no-password", "--no-psqlrc", "--tuples-only", "--no-align", "--quiet", "--set=ON_ERROR_STOP=1", "--command="+q)
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	must := func(user, db, q string) string {
		t.Helper()
		out, err := sql(user, db, q)
		if err != nil {
			t.Fatalf("%s: %v %s", q, err, out)
		}
		return out
	}
	must("postgres", "postgres", `CREATE ROLE "shop-app" LOGIN`)
	must("postgres", "postgres", `ALTER DATABASE shop OWNER TO "shop-app"`)
	must("shop-app", "shop", "CREATE TABLE products (id serial PRIMARY KEY, name text)")
	must("shop-app", "shop", "INSERT INTO products (name) VALUES ('Fuse'), ('Socket')")

	shop := filepath.Join(ev.sites, "shop")
	write(t, filepath.Join(shop, "public", "index.php"), `<?php echo "shop";`)
	write(t, filepath.Join(shop, ".gitignore"), ".env\n")
	for _, args := range [][]string{{"init"}, {"add", "public", ".gitignore"}, {"commit", "-m", "first"}} {
		cmd := exec.Command("git", append([]string{"-C", shop, "-c", "user.name=T", "-c", "user.email=t@x", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	env := func(port int) string {
		return fmt.Sprintf("DB_CONNECTION=pgsql\nDB_HOST=127.0.0.1\nDB_PORT=%d\nDB_DATABASE=shop\nDB_USERNAME=shop-app\n", port)
	}
	add := func(branch string) engine.WorktreeStep {
		t.Helper()
		res, err := ev.e.WorktreeAdd("shop", branch, engine.WorktreeAddOptions{Database: "copy", NoInstall: true, CreatedBy: "cli"})
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range res.Steps {
			if s.Step == "database" {
				return s
			}
		}
		t.Fatalf("no database step: %+v", res.Steps)
		return engine.WorktreeStep{}
	}

	// the same database name on another PostgreSQL server isn't ours to copy
	write(t, filepath.Join(shop, ".env"), env(port+1))
	if s := add("elsewhere"); s.OK || !strings.Contains(s.Detail, "LocalSites' PostgreSQL") {
		t.Fatalf("another server: %+v", s)
	}
	write(t, filepath.Join(shop, ".env"), env(port))

	// in use: refused with the name of the app
	busy := exec.Command(psql, "--host="+filepath.Join(ev.e.P.Data, "addons", "postgres"), fmt.Sprintf("--port=%d", port),
		"--username=shop-app", "--dbname=application_name=queue-worker dbname=shop", "--no-password", "--no-psqlrc", "--command=SELECT pg_sleep(60)")
	if err := busy.Start(); err != nil {
		t.Fatal(err)
	}
	stop := func() { _ = busy.Process.Kill(); _ = busy.Wait() }
	defer stop()
	for i := 0; must("postgres", "postgres", "SELECT count(*) FROM pg_stat_activity WHERE application_name = 'queue-worker'") != "1"; i++ {
		if i > 50 {
			t.Fatal("the busy connection never opened")
		}
		time.Sleep(100 * time.Millisecond)
	}
	if s := add("busy"); s.OK || !strings.Contains(s.Detail, "in use by queue-worker") {
		t.Fatalf("in use: %+v", s)
	}
	stop()
	must("postgres", "postgres", "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE application_name = 'queue-worker'")

	if s := add("feature/x"); !s.OK {
		t.Fatalf("copy: %+v", s)
	}
	w, ok := siteIn(ev.e, "shop@feature-x")
	if !ok || w.WorktreeDBCopy != "shop_feature_x" || w.Database != "shop_feature_x" {
		t.Fatalf("worktree site = %+v", w)
	}
	if b, _ := os.ReadFile(filepath.Join(w.Path, ".env")); !strings.Contains(string(b), "DB_DATABASE=shop_feature_x\n") || !strings.Contains(string(b), "DB_USERNAME=shop-app\n") {
		t.Fatalf(".env = %q", b)
	}
	// the project's login can read, write and migrate the copy, and the original doesn't change
	must("shop-app", "shop_feature_x", "INSERT INTO products (name) VALUES ('Lamp')")
	must("shop-app", "shop_feature_x", "CREATE TABLE orders (id int)")
	if a, b := must("shop-app", "shop", "SELECT count(*) FROM products"), must("shop-app", "shop_feature_x", "SELECT count(*) FROM products"); a != "2" || b != "3" {
		t.Fatalf("rows: project %s, copy %s", a, b)
	}

	// a MySQL database that happens to have the copy's name is not the one to delete
	_, hasMySQL := lsruntime.MySQL()
	if hasMySQL {
		if _, err := ev.e.CreateDatabase("shop_feature_x"); err != nil {
			t.Fatal(err)
		}
	}
	log, err := ev.e.WorktreeRemove("shop@feature-x", engine.WorktreeRemoveOptions{DeleteDatabase: true})
	if err != nil || !strings.Contains(strings.Join(log, "\n"), "Deleted shop_feature_x") {
		t.Fatalf("remove: %v %q", err, log)
	}
	if n := must("postgres", "postgres", "SELECT string_agg(datname, ',') FROM pg_database WHERE datname LIKE 'shop%'"); n != "shop" {
		t.Fatalf("databases left: %s", n)
	}
	if hasMySQL && count(t, ev, "SELECT COUNT(*) FROM information_schema.schemata WHERE schema_name='shop_feature_x'") != 1 {
		t.Fatal("the MySQL database with the same name was deleted")
	}
	if b, _ := filepath.Glob(filepath.Join(ev.e.P.Backups, "pg-shop_feature_x-*.sql.gz")); len(b) != 1 {
		t.Fatalf("backups of the deleted copy: %v", b)
	}
}
