package engine

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha1" //nolint:gosec
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewProjectGitURLValidation(t *testing.T) {
	t.Setenv("LOCALSITES_HOME", "")
	good := []string{"https://github.com/you/repo.git", "https://gitlab.com/a/b/c", "git@github.com:you/repo.git",
		"ssh://git@example.com/you/repo.git", "ssh://example.com:2222/repo", "git@host.example:/srv/git/repo"}
	for _, u := range good {
		if err := validateGitURL(u); err != nil {
			t.Errorf("%q should be fine: %v", u, err)
		}
	}
	bad := []string{"", "  ", "-u", "--upload-pack=touch /tmp/x", "file:///tmp/repo", "FILE:///tmp/repo", "/tmp/repo", "./repo", "../repo",
		"~/repo", "http://github.com/a/b", "git://github.com/a/b", "ext::sh -c id", "https://", "https://user:token@github.com/a/b",
		"https://token@github.com/a/b", "ssh://-oProxyCommand=id/x", "https://-bad.example/x", "https://github.com/a b", "https://github.com/a\nb",
		"-git@host:repo", "git@-host:repo", "C:\\repo", "ftp://example.com/x"}
	for _, u := range bad {
		if err := validateGitURL(u); err == nil {
			t.Errorf("%q should be refused", u)
		}
	}
}

func TestNewProjectLocalRepoOnlyInsideSandbox(t *testing.T) {
	home, outside := t.TempDir(), t.TempDir()
	repo := filepath.ToSlash(filepath.Join(home, "repo.git"))
	os.MkdirAll(repo, 0o755)
	t.Setenv("LOCALSITES_HOME", "")
	if validateGitURL(repo) == nil {
		t.Fatal("a local path must be refused without a sandbox")
	}
	t.Setenv("LOCALSITES_HOME", home)
	if err := validateGitURL(repo); err != nil {
		t.Fatalf("inside the sandbox: %v", err)
	}
	if validateGitURL(outside) == nil || validateGitURL(home) == nil || validateGitURL(filepath.Join(home, "..", filepath.Base(outside))) == nil {
		t.Fatal("outside (or the sandbox itself) must be refused")
	}
	if validateGitURL("file://"+repo) == nil {
		t.Fatal("file:// stays refused")
	}
}

func TestNewProjectParseLsRemote(t *testing.T) {
	out := "ref: refs/heads/trunk\tHEAD\nabc\tHEAD\nabc\trefs/heads/trunk\ndef\trefs/heads/dev\n123\trefs/tags/v1\n"
	r := parseLsRemote(out)
	if r.DefaultBranch != "trunk" || strings.Join(r.Branches, ",") != "dev,trunk" {
		t.Fatalf("%+v", r)
	}
	if r := parseLsRemote("abc\tHEAD\nabc\trefs/heads/master\nabc\trefs/heads/x\n"); r.DefaultBranch != "master" {
		t.Fatalf("no symref: %+v", r)
	}
	for stderr, want := range map[string]string{
		"fatal: could not read Username for 'https://github.com': terminal prompts disabled": "auth",
		"git@github.com: Permission denied (publickey).":                                     "auth",
		"remote: Repository not found.\nfatal: repository 'https://x/y/' not found":          "notfound",
		"fatal: unable to access 'https://x/': Could not resolve host: x":                    "network",
	} {
		r := classifyGitError(stderr)
		got := "network"
		if r.NeedsAuth {
			got = "auth"
		} else if strings.Contains(r.Error, "No repository") {
			got = "notfound"
		}
		if got != want || r.Error == "" {
			t.Errorf("%q -> %s %+v", stderr, got, r)
		}
	}
}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=T", "-c", "user.email=t@x", "-c", "init.defaultBranch=main", "-c", "commit.gpgsign=false"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

func TestNewProjectGitProbeLocal(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	home := t.TempDir()
	t.Setenv("LOCALSITES_HOME", home)
	work := filepath.Join(home, "work")
	os.MkdirAll(work, 0o755)
	gitIn(t, work, "init")
	os.WriteFile(filepath.Join(work, "index.php"), []byte("<?php echo 1;"), 0o644)
	gitIn(t, work, "add", ".")
	gitIn(t, work, "commit", "-m", "one")
	gitIn(t, work, "branch", "feature")
	bare := filepath.ToSlash(filepath.Join(home, "bare.git"))
	gitIn(t, home, "clone", "--bare", work, bare)
	e := &Engine{}
	r, err := e.GitProbe(bare)
	if err != nil || !r.OK || r.DefaultBranch != "main" || strings.Join(r.Branches, ",") != "feature,main" {
		t.Fatalf("%+v %v", r, err)
	}
	r, err = e.GitProbe(filepath.Join(home, "nothing.git"))
	if err == nil && r.OK {
		t.Fatalf("a missing repository can't be OK: %+v", r)
	}
	if _, err := e.GitProbe("--upload-pack=x"); err == nil {
		t.Fatal("option-looking URL must be refused")
	}
}

type tarEntry struct {
	name, body, link string
	typ              byte
	mode             int64
}

func makeTarGz(t *testing.T, entries []tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Typeflag: e.typ, Mode: e.mode, Linkname: e.link, Size: int64(len(e.body))}
		if e.typ == 0 {
			h.Typeflag = tar.TypeReg
		}
		if h.Mode == 0 {
			h.Mode = 0o644
		}
		if h.Typeflag != tar.TypeReg {
			h.Size = 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			tw.Write([]byte(e.body))
		}
	}
	tw.Close()
	zw.Close()
	return buf.Bytes()
}

func TestNewProjectExtractSafety(t *testing.T) {
	ok := makeTarGz(t, []tarEntry{{name: "wordpress/", typ: tar.TypeDir, mode: 0o755}, {name: "wordpress/index.php", body: "<?php"},
		{name: "wordpress/wp-admin/", typ: tar.TypeDir}, {name: "wordpress/wp-admin/a.php", body: "a"}})
	dest := t.TempDir()
	if err := extractTarGz(bytes.NewReader(ok), dest, 1); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dest, "wp-admin", "a.php")); string(b) != "a" {
		t.Fatal("not extracted")
	}
	if _, err := os.Stat(filepath.Join(dest, "wordpress")); err == nil {
		t.Fatal("top folder should be stripped")
	}
	bad := map[string][]tarEntry{
		"traversal":        {{name: "wordpress/../../evil.php", body: "x"}},
		"traversal middle": {{name: "wordpress/a/../../../evil.php", body: "x"}},
		"absolute":         {{name: "/etc/evil", body: "x"}},
		"symlink":          {{name: "wordpress/link", typ: tar.TypeSymlink, link: "/etc"}},
		"symlink inside":   {{name: "wordpress/link", typ: tar.TypeSymlink, link: "index.php"}},
		"hardlink":         {{name: "wordpress/h", typ: tar.TypeLink, link: "../../etc/passwd"}},
		"device":           {{name: "wordpress/dev", typ: tar.TypeChar}},
		"duplicate":        {{name: "wordpress/a", body: "1"}, {name: "wordpress/a", body: "2"}},
	}
	for name, entries := range bad {
		d := t.TempDir()
		parent := filepath.Dir(d)
		if err := extractTarGz(bytes.NewReader(makeTarGz(t, entries)), d, 1); err == nil {
			t.Errorf("%s: should be refused", name)
		}
		if _, err := os.Stat(filepath.Join(parent, "evil.php")); err == nil {
			t.Errorf("%s: escaped the folder", name)
		}
	}
	if err := extractTarGz(strings.NewReader("not an archive"), t.TempDir(), 1); err == nil {
		t.Error("garbage accepted")
	}
}

func TestNewProjectFetchWordPressChecksum(t *testing.T) {
	arc := makeTarGz(t, []tarEntry{{name: "wordpress/index.php", body: "<?php"}})
	sum := sha1.Sum(arc) //nolint:gosec
	wrong := "0000000000000000000000000000000000000000"
	right := hex.EncodeToString(sum[:])
	for _, tc := range []struct {
		sha string
		ok  bool
	}{{right + "  latest.tar.gz\n", true}, {wrong, false}} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/latest.tar.gz":
				w.Write(arc)
			case "/latest.tar.gz.sha1":
				w.Write([]byte(tc.sha))
			default:
				http.NotFound(w, r)
			}
		}))
		dest := t.TempDir()
		err := fetchWordPress(srv.Client(), srv.URL, dest)
		srv.Close()
		if (err == nil) != tc.ok {
			t.Fatalf("sha %q: err = %v", tc.sha, err)
		}
		if _, statErr := os.Stat(filepath.Join(dest, "index.php")); (statErr == nil) != tc.ok {
			t.Fatalf("sha %q: extracted = %v", tc.sha, statErr == nil)
		}
	}
}

const wpSample = `<?php
define( 'DB_NAME', 'database_name_here' );
define( 'DB_USER', 'username_here' );
define( 'DB_PASSWORD', 'password_here' );
define( 'DB_HOST', 'localhost' );
define( 'DB_CHARSET', 'utf8' );
define( 'AUTH_KEY',         'put your unique phrase here' );
define( 'SECURE_AUTH_KEY',  'put your unique phrase here' );
define( 'LOGGED_IN_KEY',    'put your unique phrase here' );
define( 'NONCE_KEY',        'put your unique phrase here' );
define( 'AUTH_SALT',        'put your unique phrase here' );
define( 'SECURE_AUTH_SALT', 'put your unique phrase here' );
define( 'LOGGED_IN_SALT',   'put your unique phrase here' );
define( 'NONCE_SALT',       'put your unique phrase here' );
$table_prefix = 'wp_';
`

func TestNewProjectWPConfig(t *testing.T) {
	n := 0
	out, err := buildWPConfig([]byte(wpSample), "127.0.0.1:3307", "my_db", "ls_my_db", `p'a\ss$1`, func() string { n++; return "salt" + string(rune('a'+n)) })
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, want := range []string{"define( 'DB_NAME', 'my_db' );", "define( 'DB_USER', 'ls_my_db' );", `define( 'DB_PASSWORD', 'p\'a\\ss$1' );`,
		"define( 'DB_HOST', '127.0.0.1:3307' );", "define( 'DB_CHARSET', 'utf8' );", "$table_prefix = 'wp_';"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in\n%s", want, s)
		}
	}
	if strings.Contains(s, "put your unique phrase here") || strings.Contains(s, "_here") || n != 8 {
		t.Errorf("placeholders left (salts made: %d)\n%s", n, s)
	}
	if _, err := buildWPConfig([]byte("<?php\n"), "h", "n", "u", "p", newSalt); err == nil {
		t.Error("a sample without the lines must fail")
	}
	a, b := newSalt(), newSalt()
	if len(a) != 64 || a == b || strings.ContainsAny(a, `'\"`) {
		t.Errorf("salts: %q %q", a, b)
	}
}

func TestNewProjectFillEnv(t *testing.T) {
	laravel := "APP_NAME=Laravel\nAPP_KEY=\nAPP_URL=http://localhost\n\nDB_CONNECTION=sqlite\n# DB_HOST=127.0.0.1\n# DB_PORT=3306\n# DB_DATABASE=laravel\n#DB_USERNAME=root\n# DB_PASSWORD=\n"
	c := Credentials{Database: "shop", User: "ls_shop", Password: "pw123", Port: 3307}
	out := string(fillEnv(fillEnv([]byte(laravel), []envKV{{"APP_URL", "https://shop.test"}}, false), envDBValues([]byte(laravel), c), true))
	want := "APP_NAME=Laravel\nAPP_KEY=\nAPP_URL=https://shop.test\n\nDB_CONNECTION=mysql\nDB_HOST=127.0.0.1\nDB_PORT=3307\nDB_DATABASE=shop\nDB_USERNAME=ls_shop\nDB_PASSWORD=pw123\n"
	if out != want {
		t.Fatalf("got\n%s\nwant\n%s", out, want)
	}
	// a key that isn't there is added; APP_URL isn't invented when add is false
	if got := string(fillEnv([]byte("A=1"), []envKV{{"APP_URL", "x"}}, false)); got != "A=1" {
		t.Errorf("APP_URL invented: %q", got)
	}
	if got := string(fillEnv([]byte("A=1"), []envKV{{"B", "2"}}, true)); got != "A=1\nB=2\n" {
		t.Errorf("append: %q", got)
	}
	classic := "DB_NAME=x\nDB_USER=y\nDB_PASS=z\nDB_HOST=localhost\n"
	got := string(fillEnv([]byte(classic), envDBValues([]byte(classic), c), true))
	if got != "DB_NAME=shop\nDB_USER=ls_shop\nDB_PASS=pw123\nDB_HOST=localhost\n" {
		t.Errorf("classic: %q", got)
	}
	if got := string(fillEnv([]byte("APP_URL=\"http://a\"\n"), []envKV{{"APP_URL", "https://b.test"}}, false)); got != "APP_URL=\"https://b.test\"\n" {
		t.Errorf("quotes kept: %q", got)
	}
}

func TestNewProjectDBNameAndRepoName(t *testing.T) {
	none := func(string) bool { return false }
	if got := dbNameFor("My Shop-2.0", none); got != "my_shop_2_0" {
		t.Errorf("got %q", got)
	}
	if got := dbNameFor("shop", func(n string) bool { return n == "shop" || n == "shop_2" }); got != "shop_3" {
		t.Errorf("got %q", got)
	}
	if got := dbNameFor("!!!", none); got != "site" {
		t.Errorf("got %q", got)
	}
	for in, want := range map[string]string{"https://github.com/a/b.git": "b", "git@github.com:a/blog.git": "blog", "https://x.org/a/c/": "c"} {
		if got := repoName(in); got != want {
			t.Errorf("%s -> %s", in, got)
		}
	}
}
