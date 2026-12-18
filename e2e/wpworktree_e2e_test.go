//go:build e2e

package e2e

import (
	"database/sql"
	"io"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

// The same with WordPress itself: it installs, opens and signs in at the worktree's address, and writing
// there leaves the project's database as it was. Downloads WordPress: only with LOCALSITES_NET_TESTS=1.
func TestWorktreeRealWordPress(t *testing.T) {
	if os.Getenv("LOCALSITES_NET_TESTS") != "1" {
		t.Skip("set LOCALSITES_NET_TESTS=1 to download WordPress")
	}
	ev := setup(t)
	if _, ok := lsruntime.MySQL(); !ok {
		missing(t, "MySQL 8.4 not installed")
	}
	php, _ := lsruntime.FindPHP("8.5")
	run := func(dir, name string, args ...string) string {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
		return string(out)
	}
	id, err := ev.e.NewProject(engine.NewProjectRequest{Source: "empty", Kind: "wordpress", Name: "blog"})
	if err != nil {
		t.Fatal(err)
	}
	if j := waitJob(t, ev.e, id, 5*time.Minute); j.State != "done" {
		t.Fatalf("%+v", j)
	}
	blog := filepath.Join(ev.sites, "blog")
	// WordPress sends nothing out: no web requests (they could also reach a real blog.test here), no email
	write(t, filepath.Join(blog, "wp-content", "mu-plugins", "offline.php"), `<?php
add_filter('pre_http_request', fn() => new WP_Error('offline', 'offline'));
function wp_mail() { return true; }`)
	write(t, filepath.Join(blog, ".htaccess"), "RewriteEngine On\nRewriteRule ^index\\.php$ - [L]\nRewriteCond %{REQUEST_FILENAME} !-f\nRewriteCond %{REQUEST_FILENAME} !-d\nRewriteRule . /index.php [L]\n")
	write(t, filepath.Join(blog, ".gitignore"), "wp-config.php\nwp-content/uploads/\n")
	const password = "only-in-this-sandbox"
	install := filepath.Join(ev.home, "install.php")
	write(t, install, `<?php
define('WP_INSTALLING', true);
$_SERVER['HTTP_HOST'] = 'blog.test'; $_SERVER['HTTPS'] = 'on'; $_SERVER['REQUEST_URI'] = '/';
define('WP_SITEURL', 'https://blog.test');
require 'wp-load.php';
require 'wp-admin/includes/upgrade.php';
wp_install('Blog', 'boss', 'boss@example.com', true, '', '`+password+`');
update_option('permalink_structure', '/%postname%/');
wp_insert_post(['post_title' => 'Linked', 'post_name' => 'linked', 'post_status' => 'publish', 'post_author' => 1,
	'post_content' => '<!-- wp:paragraph --><p><a href="https://blog.test/hello-world/">inside</a></p><!-- /wp:paragraph -->']);`)
	run(blog, php.CLI, install)
	if code, body := ev.get("https://blog.test/linked/"); code != 200 || !strings.Contains(body, `href="https://blog.test/hello-world/"`) {
		t.Fatalf("the project itself: %d %.500s", code, body)
	}
	for _, a := range [][]string{{"init", "-q"}, {"add", "."}, {"commit", "-qm", "first"}} {
		run(blog, "git", append([]string{"-c", "user.name=T", "-c", "user.email=t@x", "-c", "init.defaultBranch=main", "-c", "commit.gpgsign=false"}, a...)...)
	}
	admin := ev.adminDB(t)
	defer admin.Close()
	state := func() string { // every table's contents
		t.Helper()
		var all strings.Builder
		rows, err := admin.Query("CHECKSUM TABLE blog.wp_" + strings.Join([]string{"options", "posts", "postmeta", "users", "usermeta", "terms", "term_taxonomy", "term_relationships", "termmeta", "comments", "commentmeta", "links"}, ", blog.wp_"))
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var table, sum string // a missing table is NULL, which fails here
			if err := rows.Scan(&table, &sum); err != nil {
				t.Fatal(err)
			}
			all.WriteString(table + " " + sum + "\n")
		}
		return all.String()
	}
	before := state()
	config, _ := os.ReadFile(filepath.Join(blog, "wp-config.php"))

	res, err := ev.e.WorktreeAdd("blog", "fx", engine.WorktreeAddOptions{Database: "copy", NoInstall: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range res.Steps {
		if s.Step == "database" {
			t.Log(s.Detail)
			if !s.OK {
				t.Fatalf("%+v", s)
			}
		}
	}
	for _, page := range []string{"/", "/linked/", "/hello-world/", "/wp-json/", "/wp-login.php"} {
		code, body := ev.get("https://fx.blog.test" + page)
		if code != 200 || !strings.Contains(body, "fx.blog.test") {
			t.Errorf("%s: %d %.500s", page, code, body)
		}
		for _, old := range []string{"//blog.test", `\/\/blog.test`} {
			if i := strings.Index(body, old); i >= 0 {
				t.Errorf("%s still links to the project: %.200s", page, body[max(0, i-80):])
			}
		}
	}

	// sign in there, as in a browser
	browser := *ev.client
	browser.Jar, _ = cookiejar.New(nil)
	browser.CheckRedirect = nil
	login := "https://fx.blog.test/wp-login.php"
	if r, err := browser.Get(login); err != nil {
		t.Fatal(err)
	} else {
		r.Body.Close()
	}
	r, err := browser.PostForm(login, url.Values{"log": {"boss"}, "pwd": {password}, "testcookie": {"1"}})
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if r.StatusCode != 200 || r.Request.URL.String() != "https://fx.blog.test/wp-admin/" || !strings.Contains(string(page), "wpadminbar") {
		t.Fatalf("signing in ended at %s: %d %.500s", r.Request.URL, r.StatusCode, page)
	}

	// write there
	fx, _ := siteIn(ev.e, "blog@fx")
	add := filepath.Join(ev.home, "add.php")
	write(t, add, `<?php require 'wp-load.php'; echo DB_NAME, ' ', wp_insert_post(['post_title' => 'Only here', 'post_name' => 'only-here', 'post_status' => 'publish']) > 0 ? 'added' : 'failed';`)
	if out := run(fx.Path, php.CLI, add); !strings.Contains(out, "blog_fx added") {
		t.Fatalf("adding a post: %s", out)
	}
	if code, _ := ev.get("https://fx.blog.test/only-here/"); code != 200 {
		t.Errorf("the new post: %d", code)
	}
	if after := state(); after != before {
		t.Errorf("the project's database changed:\n%s\n%s", before, after)
	}
	if b, _ := os.ReadFile(filepath.Join(blog, "wp-config.php")); string(b) != string(config) {
		t.Error("the project's wp-config.php changed")
	}
	if code, _ := ev.get("https://blog.test/only-here/"); code != 404 {
		t.Errorf("the worktree's post in the project: %d", code)
	}
	if code, body := ev.get("https://blog.test/linked/"); code != 200 || strings.Contains(body, "fx.blog.test") {
		t.Errorf("the project afterwards: %d", code)
	}
}
