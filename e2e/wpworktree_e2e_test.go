//go:build e2e

package e2e

import (
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/localsites/localsites/internal/config"
	"github.com/localsites/localsites/internal/engine"
	lsruntime "github.com/localsites/localsites/internal/runtime"
)

// A copied WordPress database opens at the worktree's address, and nothing reaches the project's own.
func TestWorktreeWordPressCopy(t *testing.T) {
	if _, ok := lsruntime.MySQL(); !ok {
		missing(t, "MySQL 8.4 not installed")
	}
	ev := setup(t)
	git := func(dir string, args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=T", "-c", "user.email=t@x", "-c", "init.defaultBranch=main", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	creds, err := ev.e.CreateDatabase("blog")
	if err != nil {
		t.Fatal(err)
	}
	blog := filepath.Join(ev.sites, "blog")
	cfg := "<?php\ndefine( 'DB_NAME', 'blog' );\ndefine( 'DB_USER', '" + creds.User + "' );\ndefine( 'DB_PASSWORD', '" + creds.Password + "' );\ndefine( 'DB_HOST', 'localhost' );\n$table_prefix = 'x9_';\n"
	write(t, filepath.Join(blog, "wp-config.php"), cfg)
	write(t, filepath.Join(blog, "wp-load.php"), "<?php")
	write(t, filepath.Join(blog, "index.php"), `<?php require __DIR__.'/wp-config.php'; $d = new mysqli(DB_HOST, DB_USER, DB_PASSWORD, DB_NAME); echo DB_NAME, ' ', $d->query("SELECT option_value FROM {$table_prefix}options WHERE option_name='home'")->fetch_row()[0];`)
	write(t, filepath.Join(blog, ".gitignore"), "wp-config.php\n")
	git(blog, "init")
	git(blog, "add", ".")
	git(blog, "commit", "-m", "first")

	admin := ev.adminDB(t)
	defer admin.Close()
	serialized := `a:1:{s:3:"url";s:17:"https://blog.test";}`
	for _, q := range [][]any{
		{"CREATE TABLE blog.x9_options (option_id INT PRIMARY KEY AUTO_INCREMENT, option_name VARCHAR(191) UNIQUE, option_value LONGTEXT)"},
		{"INSERT INTO blog.x9_options (option_name, option_value) VALUES ('siteurl','https://blog.test/wp'),('home','https://blog.test'),('widget', ?)", serialized},
		{"CREATE TABLE blog.x9_users (ID INT PRIMARY KEY, user_url VARCHAR(20))"},
		{"INSERT INTO blog.x9_users VALUES (1, 'https://blog.test'), (2, 'https://blog.test/12')"}, // the second won't fit
		{"CREATE TABLE blog.x9_posts (ID INT PRIMARY KEY, guid VARCHAR(255), post_content LONGTEXT)"},
		{"INSERT INTO blog.x9_posts VALUES (1, 'https://blog.test/?p=1', ?), (2, '', ?)",
			`<a href="https://blog.test/a">x</a> <a href="http://blog.test">y</a> https://www.example.com/live https://notblog.test me@blog.test`,
			`{"link":"https:\/\/blog.test\/shop"}`},
	} {
		if _, err := admin.Exec(q[0].(string), q[1:]...); err != nil {
			t.Fatal(err)
		}
	}
	ev.set("blog", engine.SitePatch{Enabled: on(), PHP: str("8.5"), DBServer: str(config.DBLocalSites)})

	res, err := ev.e.WorktreeAdd("blog", "fx", engine.WorktreeAddOptions{Database: "copy", NoInstall: true})
	if err != nil {
		t.Fatal(err)
	}
	var step engine.WorktreeStep
	for _, s := range res.Steps {
		if s.Step == "database" {
			step = s
		}
	}
	if !step.OK || !strings.Contains(step.Detail, "Copied database blog to blog_fx") || !strings.Contains(step.Detail, "2 values") {
		t.Fatalf("step = %+v", step)
	}
	text := func(q string) string {
		t.Helper()
		var s string
		if err := admin.QueryRow(q).Scan(&s); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return s
	}
	for q, want := range map[string]string{
		"SELECT option_value FROM blog_fx.x9_options WHERE option_name='home'":    "https://fx.blog.test",
		"SELECT option_value FROM blog_fx.x9_options WHERE option_name='siteurl'": "https://fx.blog.test/wp",
		"SELECT option_value FROM blog_fx.x9_options WHERE option_name='widget'":  serialized,
		"SELECT user_url FROM blog_fx.x9_users WHERE ID=1":                        "https://fx.blog.test",
		"SELECT user_url FROM blog_fx.x9_users WHERE ID=2":                        "https://blog.test/12",
		"SELECT guid FROM blog_fx.x9_posts WHERE ID=1":                            "https://blog.test/?p=1",
		"SELECT post_content FROM blog_fx.x9_posts WHERE ID=1":                    `<a href="https://fx.blog.test/a">x</a> <a href="http://fx.blog.test">y</a> https://www.example.com/live https://notblog.test me@blog.test`,
		"SELECT post_content FROM blog_fx.x9_posts WHERE ID=2":                    `{"link":"https:\/\/fx.blog.test\/shop"}`,
		"SELECT option_value FROM blog.x9_options WHERE option_name='home'":       "https://blog.test",
		"SELECT post_content FROM blog.x9_posts WHERE ID=2":                       `{"link":"https:\/\/blog.test\/shop"}`,
	} {
		if got := text(q); got != want {
			t.Errorf("%s\n got %s\nwant %s", q, got, want)
		}
	}
	// the main project's file is as it was; the worktree's has its own login, private to the person
	if b, _ := os.ReadFile(filepath.Join(blog, "wp-config.php")); string(b) != cfg {
		t.Fatalf("the project's wp-config.php changed:\n%s", b)
	}
	fx, _ := siteIn(ev.e, "blog@fx")
	b, _ := os.ReadFile(filepath.Join(fx.Path, "wp-config.php"))
	if strings.Contains(string(b), creds.Password) || !strings.Contains(string(b), "'blog_fx'") {
		t.Fatalf("the worktree's wp-config.php:\n%s", b)
	}
	if st, err := os.Stat(filepath.Join(fx.Path, "wp-config.php")); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v %v", st, err)
	}
	if _, body := ev.get("https://fx.blog.test/"); !strings.Contains(body, "blog_fx https://fx.blog.test") {
		t.Fatalf("page = %q", body)
	}
	own, err := ev.e.DatabaseCredentials("blog_fx")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(res.Log, "\n")+step.Detail, own.Password) {
		t.Fatal("password in the result")
	}

	// the copy's login, which did the rewriting, can't reach the project's database
	dc := mysql.NewConfig()
	dc.User, dc.Passwd, dc.Net, dc.Addr = own.User, own.Password, "unix", own.Socket
	asCopy, err := sql.Open("mysql", dc.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	defer asCopy.Close()
	if _, err := asCopy.Exec("UPDATE blog_fx.x9_posts SET guid = '' WHERE ID = 2"); err != nil {
		t.Fatal(err)
	}
	if _, err := asCopy.Exec("UPDATE blog.x9_posts SET guid = '' WHERE ID = 2"); err == nil || !strings.Contains(err.Error(), "denied") {
		t.Fatalf("the copy's login on the project's database: %v", err)
	}

	// a step that fails leaves the worktree without a database, not on the project's, and says so
	if _, err := admin.Exec("DELETE FROM blog.x9_options WHERE option_name='home'"); err != nil {
		t.Fatal(err)
	}
	res, err = ev.e.WorktreeAdd("blog", "half", engine.WorktreeAddOptions{Database: "copy", NoInstall: true})
	if err != nil {
		t.Fatal(err)
	}
	half, _ := siteIn(ev.e, "blog@half")
	if _, err := os.Stat(filepath.Join(half.Path, "wp-config.php")); err == nil || half.WorktreeDBCopy != "blog_half" || !strings.Contains(strings.Join(res.Log, "\n"), "doesn't use it yet and has no database") {
		t.Fatalf("after a failed step: %v copy=%q log=%q", err, half.WorktreeDBCopy, res.Log)
	}

	// a branch that carries its own wp-config.php: nothing is copied
	git(blog, "checkout", "-b", "tracked")
	git(blog, "add", "-f", "wp-config.php")
	git(blog, "commit", "-m", "config")
	git(blog, "branch", "own")
	res, err = ev.e.WorktreeAdd("blog", "own", engine.WorktreeAddOptions{Database: "copy", NoInstall: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range res.Steps {
		if s.Step == "database" && s.OK {
			t.Fatalf("copied although the branch names the project's database: %+v", s)
		}
	}
	if n := count(t, ev, "SELECT COUNT(*) FROM information_schema.schemata WHERE schema_name='blog_own'"); n != 0 {
		t.Fatal("a copy was made")
	}
}
