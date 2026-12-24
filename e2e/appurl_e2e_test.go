//go:build e2e

package e2e

import (
	"github.com/localsites/localsites/internal/config"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/localsites/localsites/internal/engine"
)

func TestAppURLFix(t *testing.T) {
	ev := setup(t)
	for name, c := range map[string]string{
		"httpapp":  "APP_URL=http://httpapp.test\n",
		"localapp": "APP_URL=\"http://localhost\"\n",
		"okapp":    "APP_URL=https://okapp.test/\n",
		"nourl":    "APP=1\n",
	} {
		write(t, filepath.Join(ev.sites, name, "index.php"), `<?php echo 1;`)
		write(t, filepath.Join(ev.sites, name, ".env"), c)
		ev.set(name, engine.SitePatch{Enabled: on(), PHP: str("8.5")})
	}
	for name, want := range map[string]string{"httpapp": "https://httpapp.test", "localapp": "https://localapp.test", "okapp": "", "nourl": ""} {
		s, _ := siteByFolder(ev.e, name)
		if s.AppURLFix != want {
			t.Errorf("%s: app_url_fix = %q, want %q (%v)", name, s.AppURLFix, want, s.Problems)
		}
	}
	if s, _ := siteByFolder(ev.e, "localapp"); len(s.Problems) == 0 || !strings.Contains(strings.Join(s.Problems, "|"), "APP_URL in .env is http://localhost; the site is at https://localapp.test") {
		t.Errorf("problem text: %v", s.Problems)
	}

	env := filepath.Join(ev.sites, "localapp", ".env")
	write(t, env, "# keep\nAPP_NAME=Shop\nAPP_URL=\"http://localhost\"\nDB_PASS=s3\n")
	log, err := ev.e.FixAppURL("localapp")
	if err != nil || len(log) == 0 || !strings.Contains(log[0], "APP_URL is now https://localapp.test") {
		t.Fatalf("fix: %v %v", log, err)
	}
	if b, _ := os.ReadFile(env); string(b) != "# keep\nAPP_NAME=Shop\nAPP_URL=\"https://localapp.test\"\nDB_PASS=s3\n" {
		t.Fatalf("env after fix:\n%s", b)
	}
	if s, _ := siteByFolder(ev.e, "localapp"); s.AppURLFix != "" {
		t.Errorf("still flagged: %v", s.Problems)
	}
	if _, err := ev.e.FixAppURL("nourl"); err == nil {
		t.Error("no APP_URL must fail")
	}
	backups := 0
	filepath.WalkDir(ev.home, func(p string, d os.DirEntry, _ error) error {
		if d != nil && strings.HasPrefix(d.Name(), ".env.localsites-backup-") {
			backups++
		}
		return nil
	})
	if backups != 1 {
		t.Errorf("backups = %d, want 1", backups)
	}
	if _, err := ev.e.RestoreEnv("localapp"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(env); !strings.Contains(string(b), "http://localhost") {
		t.Errorf("restore-env did not undo the fix:\n%s", b)
	}
	if s, _ := siteByFolder(ev.e, "localapp"); s.DBServer != config.DBLocalSites {
		t.Errorf("undoing an APP_URL fix moved the project to another MySQL: %s", s.DBServer)
	}
}
