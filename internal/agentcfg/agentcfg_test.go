package agentcfg

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestConnectKeepsOtherSettings(t *testing.T) {
	home := t.TempDir()
	Home = func() string { return home }
	defer func() { Home = func() string { h, _ := os.UserHomeDir(); return h } }()
	cursor := filepath.Join(home, ".cursor", "mcp.json")
	os.MkdirAll(filepath.Dir(cursor), 0o755)
	os.WriteFile(cursor, []byte(`{"mcpServers":{"github":{"command":"gh-mcp"}},"other":1}`), 0o600)

	added, err := Connect("cursor", fakeServer(t, "ok"))
	if err != nil || !strings.Contains(added, `"command"`) {
		t.Fatalf("connect: %v %s", err, added)
	}
	var m map[string]any
	b, _ := os.ReadFile(cursor)
	json.Unmarshal(b, &m)
	servers := m["mcpServers"].(map[string]any)
	if servers["github"] == nil || m["other"] == nil {
		t.Fatalf("other settings lost: %s", b)
	}
	if st, _ := os.Stat(cursor); runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Fatalf("file mode changed: %v", st.Mode())
	}
	backups, _ := filepath.Glob(cursor + ".localsites-backup-*")
	if len(backups) != 1 {
		t.Fatalf("expected a backup, got %v", backups)
	}
	var found bool
	for _, c := range List(fakeServer(t, "ok")) {
		if c.ID == "cursor" {
			found = c.Found && c.Connected
		}
	}
	if !found {
		t.Fatal("cursor should show as connected")
	}
	if err := Disconnect("cursor"); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(cursor)
	if strings.Contains(string(b), "localsites") || !strings.Contains(string(b), "gh-mcp") {
		t.Fatalf("disconnect must remove only our entry: %s", b)
	}

	// VS Code uses "servers" with a type field; a missing file is created
	os.MkdirAll(filepath.Join(settingsDir(runtime.GOOS, home), "Code", "User"), 0o755)
	if _, err := Connect("vscode", "/x"); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(filepath.Join(settingsDir(runtime.GOOS, home), "Code", "User", "mcp.json"))
	if !strings.Contains(string(b), `"servers"`) || !strings.Contains(string(b), `"stdio"`) {
		t.Fatalf("vscode config: %s", b)
	}
}

func TestRefusesFilesWithComments(t *testing.T) {
	home := t.TempDir()
	Home = func() string { return home }
	defer func() { Home = func() string { h, _ := os.UserHomeDir(); return h } }()
	f := filepath.Join(home, ".codeium", "windsurf", "mcp_config.json")
	os.MkdirAll(filepath.Dir(f), 0o755)
	orig := "{\n  // my servers\n  \"mcpServers\": {}\n}"
	os.WriteFile(f, []byte(orig), 0o644)
	if _, err := Connect("windsurf", "/x"); err == nil {
		t.Fatal("file with comments was changed")
	}
	if b, _ := os.ReadFile(f); string(b) != orig {
		t.Fatal("file was modified")
	}
	if _, err := Connect("zed", "/x"); err == nil {
		t.Fatal("zed must be manual")
	}
	for _, c := range List("/x") {
		if c.ID == "zed" && (c.Manual == "" || c.Config != filepath.Join(home, ".config", "zed", "settings.json")) {
			t.Fatalf("zed shows its lines and where they go: %+v", c)
		}
	}
}

// The test program stands in for LocalSites' MCP server when AGENTCFG_FAKE says how it should behave.
func TestMain(m *testing.M) {
	os.Unsetenv("APPDATA") // tests use their own home, never the real settings folder
	os.Unsetenv("XDG_CONFIG_HOME")
	switch os.Getenv("AGENTCFG_FAKE") {
	case "":
		os.Exit(m.Run())
	case "ok", "other":
		name := map[string]string{"ok": "localsites", "other": "someone-else"}[os.Getenv("AGENTCFG_FAKE")]
		if line, _ := bufio.NewReader(os.Stdin).ReadString('\n'); strings.Contains(line, `"initialize"`) && len(os.Args) > 1 && os.Args[1] == "mcp" {
			fmt.Printf(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18","serverInfo":{"name":%q}}}`+"\n", name)
		}
		io.Copy(io.Discard, os.Stdin)
	case "crash":
		fmt.Fprintln(os.Stderr, "LocalSites is not running")
		os.Exit(1)
	case "silent":
		time.Sleep(time.Minute)
	}
	os.Exit(0)
}

func fakeServer(t *testing.T, mode string) string {
	t.Setenv("AGENTCFG_FAKE", mode)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return exe
}

func TestConnectedOnlyWhenTheServerAnswers(t *testing.T) {
	handshakeTimeout = 2 * time.Second
	exe := fakeServer(t, "ok")
	link := filepath.Join(t.TempDir(), "localsites") // the app's CLI link is the same program
	if err := os.Symlink(exe, link); err != nil {
		link = exe // Windows without the right to make links
	}
	other := filepath.Join(t.TempDir(), "LocalSites")
	os.WriteFile(other, []byte("#!/bin/sh\n"), 0o755)
	entry := func(cmd string, extra string) map[string]any {
		var e map[string]any
		if err := json.Unmarshal([]byte(`{"command":`+strconv.Quote(cmd)+extra+`}`), &e); err != nil {
			t.Fatal(err)
		}
		return e
	}
	for _, c := range []struct {
		name, mode string
		e          map[string]any
		want       bool
		problem    string
	}{
		{"works", "ok", entry(exe, `,"args":["mcp"]`), true, ""},
		{"stdio type", "ok", entry(exe, `,"type":"stdio","args":["mcp"]`), true, ""},
		{"with --allow-secrets", "ok", entry(exe, `,"args":["mcp","--allow-secrets"]`), true, ""},
		{"through the CLI link", "ok", entry(link, `,"args":["mcp"]`), true, ""},
		{"no mcp", "ok", entry(exe, ``), false, `"mcp" is missing`},
		{"other argument", "ok", entry(exe, `,"args":["mcp","--x"]`), false, `"mcp" is missing`},
		{"switched off", "ok", entry(exe, `,"args":["mcp"],"disabled":true`), false, "switched off"},
		{"over http", "ok", entry(exe, `,"type":"http","args":["mcp"]`), false, "stdio"},
		{"another program", "ok", entry(other, `,"args":["mcp"]`), false, "another copy"},
		{"missing program", "ok", entry("/nowhere/LocalSites", `,"args":["mcp"]`), false, "another copy"},
		{"server fails", "crash", entry(exe, `,"args":["mcp"]`), false, "LocalSites is not running"},
		{"server hangs", "silent", entry(exe, `,"args":["mcp"]`), false, "in time"},
		{"another server answers", "other", entry(exe, `,"args":["mcp"]`), false, "another MCP server"},
	} {
		t.Setenv("AGENTCFG_FAKE", c.mode)
		got, problem := check(c.e, exe)
		if got != c.want || !strings.Contains(problem, c.problem) || c.want != (problem == "") {
			t.Errorf("%s: %v %q", c.name, got, problem)
		}
	}
}

func TestListReadsClaudeCodeSettings(t *testing.T) {
	home := t.TempDir()
	Home = func() string { return home }
	defer func() { Home = func() string { h, _ := os.UserHomeDir(); return h } }()
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	exe := fakeServer(t, "ok")
	bin := filepath.Join(home, ".local", "bin", "claude")
	os.MkdirAll(filepath.Dir(bin), 0o755)
	os.WriteFile(bin, []byte("#!/bin/sh\nexit 1\n"), 0o755) // never run by List
	os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"oauthAccount":{},"mcpServers":{"localsites":{"type":"stdio","command":`+strconv.Quote(exe)+`,"args":["mcp"]}}}`), 0o600)
	for _, c := range List(exe) {
		if c.ID == "claude-code" && (!c.Found || !c.Connected || c.Problem != "") {
			t.Fatalf("claude code: %+v", c)
		}
	}
	os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"mcpServers":{}}`), 0o600)
	for _, c := range List(exe) {
		if c.ID == "claude-code" && c.Connected {
			t.Fatal("no entry, yet connected")
		}
	}
}

func TestSettingsDir(t *testing.T) {
	home, other := t.TempDir(), t.TempDir()
	for _, c := range []struct{ goos, env, want string }{
		{"darwin", "", filepath.Join(home, "Library", "Application Support")},
		{"linux", "", filepath.Join(home, ".config")},
		{"linux", "XDG_CONFIG_HOME", other},
		{"windows", "", filepath.Join(home, "AppData", "Roaming")},
		{"windows", "APPDATA", other},
	} {
		t.Run(c.goos+" "+c.env, func(t *testing.T) {
			if c.env != "" {
				t.Setenv(c.env, other)
			}
			if got := settingsDir(c.goos, home); got != c.want {
				t.Fatalf("%s, want %s", got, c.want)
			}
		})
	}
	t.Setenv("XDG_CONFIG_HOME", "relative") // the XDG rules say to ignore it
	if got := settingsDir("linux", home); got != filepath.Join(home, ".config") {
		t.Fatal(got)
	}
}

// Claude Desktop is found, connected and disconnected where this system keeps its settings; the rest stays.
func TestClaudeDesktopHere(t *testing.T) {
	home := t.TempDir()
	Home = func() string { return home }
	defer func() { Home = func() string { h, _ := os.UserHomeDir(); return h } }()
	dir := filepath.Join(settingsDir(runtime.GOOS, home), "Claude")
	file := filepath.Join(dir, "claude_desktop_config.json")
	if _, err := Connect("claude-desktop", "/x/LocalSites"); err == nil {
		t.Fatal("connected an app that isn't installed")
	}
	os.MkdirAll(dir, 0o755)
	os.WriteFile(file, []byte(`{"theme":"dark","mcpServers":{"other":{"command":"o"}}}`), 0o600)
	if _, err := Connect("claude-desktop", "/x/LocalSites"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(file)
	if s := string(b); !strings.Contains(s, "/x/LocalSites") || !strings.Contains(s, `"other"`) || !strings.Contains(s, `"dark"`) {
		t.Fatal(s)
	}
	if err := Disconnect("claude-desktop"); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(file)
	if s := string(b); strings.Contains(s, "localsites") || !strings.Contains(s, `"other"`) {
		t.Fatal(s)
	}
	if old, _ := filepath.Glob(file + ".localsites-backup-*"); len(old) == 0 {
		t.Fatal("no backup")
	}
}
