//go:build !windows

package engine

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/localsites/localsites/internal/config"
	"github.com/localsites/localsites/internal/proc"
	"github.com/localsites/localsites/internal/runtime"
	"github.com/localsites/localsites/internal/secrets"
	"github.com/localsites/localsites/internal/services"
)

func TestEnvLines(t *testing.T) {
	text := "# c\nA=plain\nB=\"two words\"\r\nC='$2y$x'\nD=x # note\nE=\"a\\nb\"\nF=${A}\nG=\nH=\"-----BEGIN\nI=inside\nend\"\nJ=1\nJ=2\nexport K=k\nVITE_L=l\nM=pre$post\nN=a=b\n"
	want := map[string]string{"A": "!", "B": "two words", "C": "!", "D": "!", "E": "!", "F": "!", "G": "", "H": "!", "J": "!", "K": "k", "VITE_L": "!", "M": "!", "N": "a=b"}
	seen := map[string]bool{}
	for _, l := range envLines(text) {
		seen[l.name] = true
		w, ok := want[l.name]
		if !ok || (w == "!") != (l.problem != "") || w != "!" && w != l.value {
			t.Errorf("%s = %q (%s), want %q", l.name, l.value, l.problem, w)
		}
	}
	for n := range want {
		if !seen[n] {
			t.Errorf("%s not found", n)
		}
	}
	if got := blankKeys(text, map[string]string{"B": "two words", "K": "k", "A": "plain", "N": "another value"}); got != strings.NewReplacer("A=plain", "A=", `B="two words"`, "B=", "K=k", "K=").Replace(text) {
		t.Errorf("blankKeys changed more than A, B and K:\n%q", got)
	}
}

// Every value that valueProblem accepts must reach PHP exactly, and only through the pipe.
func TestFPMSecretsReachPHP(t *testing.T) {
	vals := map[string]string{"Q": `a"b'c'''`, "DOLLAR": `pa$$w0rd${HOME}$X`, "SEMI": "x;y#z = 1", "SPACE": " lead trail ", "BACK": `a\nb\\c\`, "UTF": "pässwörd",
		"PUNCT": "[x]{y}(z)&|!~^", "BOOL": "true", "NONE": "none", "NUM": "0123", "LONG": strings.Repeat("k", 8000)}
	for k, v := range vals {
		if p := valueProblem(v); p != "" {
			t.Fatalf("%s: %s", k, p)
		}
	}
	tested := 0
	for _, v := range runtime.PHPVersions() {
		dir, err := os.MkdirTemp("", "lsf")
		if err != nil {
			t.Fatal(err)
		}
		defer os.RemoveAll(dir)
		pools := []services.FPMPool{{Name: "one", Socket: filepath.Join(dir, "1"), ErrorLog: filepath.Join(dir, "l"), TmpDir: dir, Secrets: vals}, {Name: "two", Socket: filepath.Join(dir, "2"), ErrorLog: filepath.Join(dir, "l"), TmpDir: dir}}
		text := services.FPMConfig(v.Version, filepath.Join(dir, "e"), pools)
		conf := filepath.Join(dir, "c")
		if strings.Contains(text, "pässwörd") {
			t.Fatal("a value is in the settings file")
		}
		if err := os.WriteFile(conf, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(v.FPM, "-n", "-tt", "-y", conf) // -tt prints the settings as PHP-FPM read them
		started, err := proc.WithPipe(cmd, services.FPMSecrets(pools))
		if err != nil {
			t.Fatal(err)
		}
		out, err := cmd.CombinedOutput()
		started()
		if err != nil {
			t.Fatalf("PHP %s: %v\n%s", v.Version, err, out)
		}
		one, two, _ := strings.Cut(string(out), "[two]")
		for k, val := range vals {
			if k != "LONG" && !strings.Contains(one, "env["+k+"] = "+val+"\n") { // its log line is cut at 1,024 characters
				t.Errorf("PHP %s: %s did not arrive as %q", v.Version, k, val)
			}
			if strings.Contains(two, "env["+k+"]") {
				t.Errorf("PHP %s: another project got %s", v.Version, k)
			}
		}
		tested++
	}
	if tested == 0 {
		t.Skip("PHP is not installed")
	}
}

func TestSuggestedKeys(t *testing.T) {
	for name, want := range map[string]bool{"STRIPE_SECRET": true, "MAIL_PASSWORD": true, "OPENAI_API_KEY": true, "STRIPE_KEY": false, "RECAPTCHA_SITE_KEY": false, "APP_KEY": false, "DB_PASSWORD": false, "APP_NAME": false} {
		if got := suggestKey(name) && !shownKey(name, "x"); got != want {
			t.Errorf("%s suggested: %v", name, got)
		}
	}
	if !shownKey("PAY_KEY", "pk_test_1") {
		t.Error("a publishable key would be suggested")
	}
}

func TestProtectAndPutBack(t *testing.T) {
	e, dir := envEngine(t)
	file := filepath.Join(dir, ".env")
	const text = "APP_KEY=base64:abc=\r\nSTRIPE_SECRET=\"sk_FAKE_1234567890\" \r\n# keep\r\nMAIL_TOKEN='it is ok'\r\nDB_PASSWORD=root\r\n"
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	read := func() string { b, _ := os.ReadFile(file); return string(b) }
	write(text)
	k, err := e.EnvKeys("shop")
	if err != nil || k.Unavailable != "" {
		t.Fatal(err, k.Unavailable)
	}
	var sug []string
	for _, x := range k.Keys {
		if x.Suggested {
			sug = append(sug, x.Name)
		}
	}
	if !slices.Equal(sug, []string{"STRIPE_SECRET", "MAIL_TOKEN"}) {
		t.Errorf("suggested %v", sug)
	}
	cache := laravelCache(dir)
	_ = os.MkdirAll(filepath.Dir(cache), 0o755)
	_ = os.WriteFile(cache, []byte("<?php"), 0o600)
	if _, err := e.ProtectEnv("shop", []string{"STRIPE_SECRET"}, false); err == nil || read() != text {
		t.Error("protected although Laravel's cache holds the key")
	}
	if _, err := e.ProtectEnv("shop", []string{"STRIPE_SECRET", "MISSING"}, true); err == nil || read() != text {
		t.Error("an unknown name must change nothing")
	}
	bak := filepath.Join(e.envBackupDir("shop"), envBackupPrefix+"20260101-000000")
	_ = os.MkdirAll(filepath.Dir(bak), 0o700)
	if err := os.WriteFile(bak, []byte("OLD=1\nSTRIPE_SECRET=sk_FAKE_1234567890\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ProtectEnv("shop", []string{"STRIPE_SECRET", "MAIL_TOKEN"}, true); err != nil {
		t.Fatal(err)
	}
	if got := read(); strings.Contains(got, "sk_FAKE") || strings.Contains(got, "it is ok") || !strings.Contains(got, "STRIPE_SECRET=\r\n# keep\r\n") || !strings.Contains(got, "DB_PASSWORD=root") {
		t.Errorf(".env after: %q", got)
	}
	if exists(cache) {
		t.Error("the config cache is still there")
	}
	s, _ := e.siteByFolder("shop")
	if got, _ := e.protectedValues(e.Store.Get(), s); got["STRIPE_SECRET"] != "sk_FAKE_1234567890" || got["MAIL_TOKEN"] != "it is ok" {
		t.Errorf("PHP would get %v", got)
	}
	s.PullRequest, s.WorktreeOf = 7, "shop"
	if got, _ := e.protectedValues(e.Store.Get(), s); len(got) != 0 {
		t.Error("a pull request's code got keys")
	}
	if got := e.redactor()("x sk_FAKE_1234567890 y"); strings.Contains(got, "sk_FAKE") {
		t.Errorf("a log shows a protected key: %q", got)
	}
	_ = filepath.WalkDir(e.P.Data, func(p string, d os.DirEntry, err error) error { // the test store is a plain file; nothing else may hold it
		if b, _ := os.ReadFile(p); err == nil && !d.IsDir() && bytes.Contains(b, []byte("sk_FAKE")) && !strings.Contains(filepath.Base(p), "secrets") {
			t.Errorf("%s holds a key", p)
		}
		return nil
	})
	if _, err := e.ReplaceEnvKey("shop", "MAIL_TOKEN", "new $value"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ReplaceEnvKey("shop", "MAIL_TOKEN", "$x"); err == nil {
		t.Error("took a value PHP would not get")
	}
	s, _ = e.siteByFolder("shop")
	if got, _ := e.protectedValues(e.Store.Get(), s); got["MAIL_TOKEN"] != "new $value" {
		t.Errorf("after replacing: %v", got)
	}
	if _, err := e.UnprotectEnv("shop", []string{"STRIPE_SECRET"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.UnprotectEnv("shop", nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(bak); string(b) != "OLD=1\nSTRIPE_SECRET=\"sk_FAKE_1234567890\" \n" { // undoing a database connection restores this file
		t.Errorf("the backup lost the key: %q", b)
	}
	if got := read(); got != strings.Replace(text, "'it is ok'", "'new $value'", 1) {
		t.Errorf(".env was not put back exactly:\n%q", got)
	}
	if c := e.Store.Get().Sites["shop"]; c.SecretID != "" || len(c.SecretNames) != 0 {
		t.Errorf("left over: %+v", c)
	}
}

// LocalSites deletes its copy of a key only when the key is really back in .env.
func TestPutBackNeverLosesAKey(t *testing.T) {
	const line = "K_SECRET=sk_FAKE_1234567890"
	for name, c := range map[string]struct{ now, want string }{
		"comment":   {"A=1\nK_SECRET= # in LocalSites\nB=2\n", "A=1\n# in LocalSites\n" + line + "\nB=2\n"},
		"twice":     {"K_SECRET=\nA=1\nK_SECRET=\n", line + "\nA=1\n" + line + "\n"},
		"used":      {"K_SECRET=\nX=\"${K_SECRET}\"\n", line + "\nX=\"${K_SECRET}\"\n"},
		"gone":      {"A=1", "A=1\n" + line + "\n"},
		"typed":     {"K_SECRET=mine\n", "K_SECRET=mine\n"},
		"in a text": {"X=\"a\nK_SECRET=\nb\"\n", "X=\"a\nK_SECRET=\nb\"\n" + line + "\n"},
	} {
		t.Run(name, func(t *testing.T) {
			e, dir := envEngine(t)
			file := filepath.Join(dir, ".env")
			_ = os.WriteFile(file, []byte(line+"\n"), 0o600)
			if _, err := e.ProtectEnv("shop", []string{"K_SECRET"}, false); err != nil {
				t.Fatal(err)
			}
			_ = os.WriteFile(file, []byte(c.now), 0o600)
			s, _ := e.siteByFolder("shop")
			if got, _ := e.protectedValues(e.Store.Get(), s); (got["K_SECRET"] != "") != (name != "typed") {
				t.Errorf("PHP would get %v", got)
			}
			if _, err := e.UnprotectEnv("shop", nil); err != nil {
				t.Fatal(err)
			}
			if b, _ := os.ReadFile(file); string(b) != c.want {
				t.Errorf("put back: %q, want %q", b, c.want)
			}
		})
	}
	if _, err := keysBack("K_SECRET=\n", map[string]string{"K_SECRET": line}, []string{"K_SECRET"}); err == nil {
		t.Error("an empty line passed for a key that is back")
	}
}

func TestProtectedKeysSurvive(t *testing.T) {
	e, dir := envEngine(t)
	file := filepath.Join(dir, ".env")
	_ = os.WriteFile(file, []byte("DB_PASSWORD=newpassword\n"), 0o600)
	bak := filepath.Join(e.envBackupDir("shop"), envBackupPrefix+"20260101-000000")
	_ = os.MkdirAll(filepath.Dir(bak), 0o700)
	_ = os.WriteFile(bak, []byte("DB_PASSWORD=original-pw\n"), 0o600)
	s, _ := e.siteByFolder("shop")
	old := s.Site // a copy from before, as a settings change holds it
	log, err := e.ProtectEnv("shop", []string{"DB_PASSWORD"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(bak); string(b) != "DB_PASSWORD=original-pw\n" || !strings.Contains(strings.Join(log, "\n"), "older value of DB_PASSWORD") {
		t.Errorf("the backup lost its own value: %q\n%v", b, log)
	}
	_ = e.Store.Update(func(c *config.Config) error { putSite(c, "shop", &old); return nil })
	if got := e.sitesWithKeys(); !slices.Equal(got, []string{"shop"}) {
		t.Fatalf("a settings change dropped the keys: %v", got)
	}
	// the app quits: the store locks, and running sites keep their keys
	real := e.Secrets
	e.Secrets = lockedStore{}
	s, _ = e.siteByFolder("shop")
	if got, err := e.protectedValues(e.Store.Get(), s); err != nil || got["DB_PASSWORD"] != "newpassword" {
		t.Errorf("locked: %v %v", got, err)
	}
	if _, err := e.ReplaceEnvKey("shop", "DB_PASSWORD", "another"); err == nil {
		t.Error("replaced a key without the store")
	}
	if got, err := e.protectedValues(e.Store.Get(), s); err != nil || got["DB_PASSWORD"] != "newpassword" {
		t.Errorf("a failed replacement took the key away: %v %v", got, err)
	}
	if got := e.redactor()("x newpassword y"); strings.Contains(got, "newpassword") {
		t.Errorf("a log shows a key while locked: %q", got)
	}
	e.envCache = nil // LocalSites restarted without the app
	if got := e.redactor()("x newpassword y"); strings.Contains(got, "newpassword") {
		t.Errorf("a log shows a key after a restart: %q", got)
	}
	if _, err := e.UnprotectEnv("shop", nil); err == nil {
		t.Error("put back without the store")
	}
	e.Secrets = real
	if got := e.keysWithoutProject(nil); len(got) != 1 || !strings.Contains(got[0].Name, "shop") {
		t.Errorf("a missing folder isn't reported: %v", got)
	}
	if got := e.keysWithoutProject(e.Sites()); len(got) != 0 {
		t.Errorf("reported a project that is there: %v", got)
	}
}

// A worktree uses its project's keys but never points at them itself: putting them back there would delete them.
func TestWorktreeNeverOwnsItsProjectsKeys(t *testing.T) {
	e, dir := envEngine(t)
	const line = "K_SECRET=sk_FAKE_1234567890\n"
	_ = os.WriteFile(filepath.Join(dir, ".env"), []byte(line), 0o600)
	wt := dir + "-feature"
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "x"}, {"worktree", "add", "-q", "-b", "feature", wt}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	_ = os.WriteFile(filepath.Join(wt, "index.php"), []byte("<?php"), 0o600)
	_ = os.WriteFile(filepath.Join(wt, ".env"), []byte("K_SECRET=\n"), 0o600)
	if _, err := e.ProtectEnv("shop", []string{"K_SECRET"}, false); err != nil {
		t.Fatal(err)
	}
	s, ok := e.siteByFolder("shop-feature")
	if !ok || s.WorktreeOf != "shop" {
		t.Fatalf("not listed as a worktree: %+v", s)
	}
	if got, _ := e.protectedValues(e.Store.Get(), s); got["K_SECRET"] == "" {
		t.Error("the worktree doesn't get its project's key")
	}
	set := s.Site
	set.Xdebug = true // as UpdateSite saves it, which needs PHP installed
	if err := e.Store.Update(func(c *config.Config) error { putSite(c, "shop-feature", &set); return nil }); err != nil {
		t.Fatal(err)
	}
	if got := e.sitesWithKeys(); !slices.Equal(got, []string{"shop"}) {
		t.Fatalf("keys belong to %v", got)
	}
	if _, err := e.HideSite("shop"); err != nil {
		t.Fatal(err)
	}
	if got := e.keysWithoutProject(e.Sites()); len(got) != 0 {
		t.Errorf("a hidden project's folder is reported as gone: %v", got)
	}
	if _, err := e.UnprotectEnv("shop-feature", nil); err == nil {
		t.Error("the worktree put back its project's keys")
	}
	if _, err := e.UnhideSite("shop"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.UnprotectEnv("shop", nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, ".env")); string(b) != line {
		t.Errorf("put back: %q", b)
	}
}

// A read that began before a save must not leave the old value in memory.
func TestSlowReadKeepsNewKey(t *testing.T) {
	e, _ := envEngine(t)
	if err := e.saveEnvStore("env-x", map[string]string{"K": "K=old"}); err != nil {
		t.Fatal(err)
	}
	e.envCache = nil
	real := e.Secrets
	e.Secrets = slowRead{real, func() {
		e.Secrets = real
		if err := e.saveEnvStore("env-x", map[string]string{"K": "K=new"}); err != nil {
			t.Error(err)
		}
	}}
	_, _ = e.envStore("env-x")
	if got, _ := e.envStore("env-x"); got["K"] != "K=new" {
		t.Errorf("remembered %v", got)
	}
}

type slowRead struct {
	secrets.Store
	after func()
}

func (s slowRead) Get(k string) (string, error) {
	v, err := s.Store.Get(k)
	s.after()
	return v, err
}

type lockedStore struct{}

func (lockedStore) Get(string) (string, error) { return "", secrets.ErrWaitingForApp }
func (lockedStore) Set(string, string) error   { return secrets.ErrWaitingForApp }
func (lockedStore) Delete(string) error        { return secrets.ErrWaitingForApp }

// envEngine has one PHP project, "shop", and keeps passwords in a file in its own folder.
func envEngine(t *testing.T) (*Engine, string) {
	t.Helper()
	home, e := sandboxEngine(t)
	root := filepath.Join(home, "Sites")
	dir := filepath.Join(root, "shop")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "index.php"), []byte("<?php"), 0o600)
	if err := e.Store.Update(func(c *config.Config) error {
		c.Settings.Roots = []config.Root{{Path: root, Label: "r"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return e, dir
}
