package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const wpCfg = `<?php
define( 'DB_NAME', 'shop' );
define( "DB_USER", "ls_shop" );
define( 'DB_PASSWORD', 'it\'s ) old' );
define( 'DB_HOST', 'localhost' );
define( 'WP_HOME', 'https://shop.test' );
$table_prefix = 'x9_';
require_once ABSPATH . 'wp-settings.php';
`

func TestWPConfigCopy(t *testing.T) {
	c := Credentials{Database: "shop_fx", User: "ls_fx", Password: `n'w\p`, Host: "127.0.0.1", Port: 13306}
	p, err := readWPConfig([]byte(wpCfg), "/sites/shop", 13306)
	if err != nil || p.prefix != "x9_" {
		t.Fatalf("plan = %+v %v", p, err)
	}
	b, err := p.copyFor(c, "shop.test", "fx.shop.test")
	out := string(b)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`'DB_NAME', 'shop_fx' )`, `"DB_USER", 'ls_fx' )`, `'DB_PASSWORD', 'n\'w\\p' )`, `'DB_HOST', '127.0.0.1:13306' )`, `'https://fx.shop.test'`, `$table_prefix = 'x9_';`} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s in\n%s", want, out)
		}
	}
	if strings.Contains(out, "old") || strings.Contains(out, "ls_shop") {
		t.Errorf("the project's login is still there:\n%s", out)
	}
}

// Anything that could leave the worktree on the project's own database is refused.
func TestWPConfigRefused(t *testing.T) {
	r := func(old, new string) string { return strings.Replace(wpCfg, old, new, 1) }
	for name, cfg := range map[string]string{
		"name from a function":   r(`'DB_NAME', 'shop'`, `'DB_NAME', getenv('DB')`),
		"name put together":      r(`'DB_NAME', 'shop'`, `'DB_NAME', 'sh' . 'op'`),
		"one of two is computed": wpCfg + "\ndefine('DB_NAME', $name);\n",
		"no host":                r(`define( 'DB_HOST', 'localhost' );`, ""),
		"another server":         r(`'localhost'`, `'db.example.com'`),
		"another local server":   r(`'localhost'`, `'127.0.0.1:8889'`),
		"multisite":              wpCfg + "\ndefine( 'MULTISITE', true );\n",
		"computed prefix":        r(`'x9_'`, `$_SERVER['P']`),
		"another file first":     r("<?php\n", "<?php\nrequire __DIR__ . '/local.php';\n"),
		"const beside a comment": r(`define( 'DB_NAME', 'shop' );`, "const DB_NAME = 'main';\n// define( 'DB_NAME', 'x' );"),
		"only in a comment":      r(`define( 'DB_NAME', 'shop' );`, "/* define( 'DB_NAME', 'x' ); */"),
		"heredoc":                r("<?php\n", "<?php\n$a = <<<X\n'\nX;\n"),
		"leaves PHP":             r("<?php\n", "<?php\n// ?> <?php define('DB_NAME', $x); ?>\n<?php\n"),
		"loads a project file":   wpCfg + "\nrequire '/sites/shop/secret.php';\n",
	} {
		if _, err := readWPConfig([]byte(cfg), "/sites/shop", 13306); err == nil {
			t.Errorf("%s: not refused", name)
		}
	}
}

func TestWPBranchWithItsOwnConfigIsRefused(t *testing.T) {
	parent, wt := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(parent, "wp-config.php"), []byte(wpCfg), 0o600)
	s := SiteView{Path: parent, Type: KindWordPress}
	if p, err := wpCopyPlan(s, wt, 13306); err != nil || p == nil {
		t.Fatalf("no config in the branch: %v %v", p, err)
	}
	cache := filepath.Join(wt, "wp-content", "object-cache.php")
	os.MkdirAll(filepath.Dir(cache), 0o755)
	os.WriteFile(cache, []byte("<?php"), 0o600)
	if _, err := wpCopyPlan(s, wt, 13306); err == nil {
		t.Fatal("a cache shared with the project must be refused")
	}
	os.Remove(cache)
	os.WriteFile(filepath.Join(wt, "wp-config.php"), []byte(wpCfg), 0o600)
	if _, err := wpCopyPlan(s, wt, 13306); err == nil {
		t.Fatal("the branch's own config names the project's database: must be refused")
	}
	// one that reads .env works the way it always did
	os.WriteFile(filepath.Join(wt, "wp-config.php"), []byte("<?php define('DB_NAME', getenv('DB_NAME'));"), 0o600)
	if _, err := wpCopyPlan(s, wt, 13306); err == nil {
		t.Fatal("reads the environment but there is no .env to change")
	}
	os.WriteFile(filepath.Join(wt, ".env"), []byte("DB_NAME=shop\n"), 0o600)
	if p, err := wpCopyPlan(s, wt, 13306); err != nil || p != nil {
		t.Fatalf("a config that reads .env: %v %v", p, err)
	}
}

func TestWPConfigCommentsAndSpacing(t *testing.T) {
	cfg := strings.Replace(wpCfg, "define( 'DB_NAME', 'shop' );", "// define('DB_NAME', 'old'); don't\n# $table_prefix = 'a_';\n/* define('DB_HOST', 'db.example.com'); */\nif ( ! defined( 'DB_NAME' ) ) DEFINE ( 'DB_NAME', 'shop' );", 1)
	p, err := readWPConfig([]byte(cfg+"?>\n"), "/sites/shop", 13306)
	if err != nil || p.database != "shop" || p.prefix != "x9_" {
		t.Fatalf("plan = %+v %v", p, err)
	}
	b, err := p.copyFor(Credentials{Database: "shop_fx", Host: "127.0.0.1", Port: 1}, "shop.test", "fx.shop.test")
	out := string(b)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "DEFINE ( 'DB_NAME', 'shop_fx' )") || !strings.Contains(out, "// define('DB_NAME', 'old'); don't") {
		t.Fatalf("copy:\n%s", out)
	}
}

func TestWPBranchConfigInDoubtIsRefused(t *testing.T) {
	parent, wt := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(wt, ".env"), []byte("DB_NAME=shop\n"), 0o600)
	for _, cfg := range []string{"<?php define ('DB_NAME', 'main');", "<?php const DB_NAME = 'main';", "<?php require 'db.php';", "<?php // getenv\nrequire 'db.php';"} {
		os.WriteFile(filepath.Join(wt, "wp-config.php"), []byte(cfg), 0o600)
		if _, err := wpCopyPlan(SiteView{Path: parent, Type: KindWordPress}, wt, 13306); err == nil {
			t.Errorf("not refused: %s", cfg)
		}
	}
}

// A pull request without the project's secrets gets a new config: none of the project's keys.
func TestWPConfigFromSample(t *testing.T) {
	c := wpConfig{text: "<?php define('STRIPE_KEY', 'sk_live'); define('AUTH_KEY', 'old');", prefix: "x9_", sample: []byte("<?php\n" +
		"define( 'DB_NAME', 'a' );\ndefine( 'DB_USER', 'a' );\ndefine( 'DB_PASSWORD', 'a' );\ndefine( 'DB_HOST', 'a' );\n$table_prefix = 'wp_';\n")}
	for _, k := range wpSaltKeys {
		c.sample = append(c.sample, "define( '"+k+"', 'put your unique phrase here' );\n"...)
	}
	b, err := c.copyFor(Credentials{Database: "shop_pr_7", User: "u", Password: "p", Host: "127.0.0.1", Port: 13306}, "shop.test", "pr-7.shop.test")
	out := string(b)
	if err != nil || strings.Contains(out, "STRIPE") || strings.Contains(out, "'old'") || strings.Contains(out, "unique phrase") || !strings.Contains(out, "$table_prefix = 'x9_';") || !strings.Contains(out, "'shop_pr_7'") {
		t.Fatalf("%v\n%s", err, out)
	}
	c.sample = []byte("<?php")
	if _, err := c.copyFor(Credentials{}, "a", "b"); err == nil {
		t.Fatal("a sample without the settings")
	}
}
