package engine

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/localsites/localsites/internal/config"
	"github.com/localsites/localsites/internal/paths"
)

func TestPHPSatisfies(t *testing.T) {
	cases := []struct {
		c, v string
		want bool
	}{
		{"^8.2", "8.1", false}, {"^8.2", "8.3", true}, {"^8.2", "9.0", false},
		{"^7.4|^8.0", "8.4", true}, {"^7.4|^8.0", "7.3", false},
		{">=8.1", "8.0", false}, {">=8.1", "9.0", true},
		{"8.2.*", "8.2", true}, {"8.2.*", "8.3", false},
		{"", "5.6", true}, {"dev-main", "5.6", true},
		{">=8.2 <8.4", "8.1", false}, {">=8.2 <8.4", "8.3", true}, {">=8.2 <8.4", "8.4", false},
		{"8.1 - 8.3", "8.0", false}, {"8.1 - 8.3", "8.3", true}, {"8.1 - 8.3", "8.4", false},
		{">=8.2, <8.4", "8.4", false}, {">= 8.2 || ^7.4", "7.4", true}, {"<=8.2", "8.3", false},
	}
	for _, c := range cases {
		if got := phpSatisfies(c.c, c.v); got != c.want {
			t.Errorf("phpSatisfies(%q, %q) = %v, want %v", c.c, c.v, got, c.want)
		}
	}
}

func TestPickPHPUsesEveryCondition(t *testing.T) {
	if got := pickPHP(">=8.2 <8.4", []string{"8.2", "8.3", "8.4"}); got != "8.3" {
		t.Errorf("pickPHP = %q, want 8.3", got)
	}
}

func TestResolvePHP(t *testing.T) {
	root := t.TempDir()
	mk := func(rel, file, body string) string {
		d := filepath.Join(root, rel)
		os.MkdirAll(d, 0o755)
		if file != "" {
			os.WriteFile(filepath.Join(d, file), []byte(body), 0o644)
		}
		return d
	}
	mk("saved", "", "")
	mk("yaml/app/src", "", "")
	os.WriteFile(filepath.Join(root, "yaml", config.ProjectFile), []byte("php: \"8.2\"\n"), 0o644)
	mk("composer", "composer.json", `{"require":{"php":"^7.4"}}`)
	outside := t.TempDir()

	cfg := config.Defaults(t.TempDir())
	cfg.Settings.Roots = []config.Root{{Path: root, Label: "root"}}
	cfg.Sites = map[string]*config.Site{"saved": {PHP: "8.1"}, "yaml": {PHP: "8.4"}}
	installed := []string{"7.4", "8.1", "8.2", "8.4"}

	cases := []struct{ dir, version, project string }{
		{filepath.Join(root, "saved"), "8.1", "saved"},
		{filepath.Join(root, "yaml", "app", "src"), "8.2", "yaml"}, // nested folder, yaml beats saved
		{filepath.Join(root, "composer"), "7.4", "composer"},
		{outside, "8.4", ""}, // newest installed
	}
	for _, c := range cases {
		if v, p := resolvePHP(cfg, c.dir, installed); v != c.version || p != c.project {
			t.Errorf("%s: got %q in %q, want %q in %q", c.dir, v, p, c.version, c.project)
		}
	}
	cfg.Settings.DefaultPHP = "8.2"
	if v, _ := resolvePHP(cfg, outside, installed); v != "8.2" {
		t.Errorf("default PHP not used outside projects: %q", v)
	}
}

func TestPHPForDirReadOnly(t *testing.T) {
	home := t.TempDir()
	t.Setenv("LOCALSITES_HOME", home)
	PHPForDir(paths.Default(), t.TempDir()) // with or without PHP installed, it must not create config
	if _, err := os.Stat(filepath.Join(home, "config")); err == nil {
		t.Fatal("PHPForDir wrote to the data folder")
	}
}
