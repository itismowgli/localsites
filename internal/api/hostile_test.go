package api

import (
	"encoding/json"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/localsites/localsites/internal/config"
	"github.com/localsites/localsites/internal/engine"
)

const secretMark = "MARK-outside-the-projects"

// Inputs that can name a file, a folder, or become part of a path.
var pathParams = map[string]bool{"folder": true, "folder_path": true, "dir": true, "file": true, "files": true, "name": true,
	"new_name": true, "branch": true, "base": true, "docroot": true, "app_path": true, "sites_root": true, "connection": true}

// How each method with such an input is covered. A new one fails the test until it is added here.
var hostileCases = map[string]string{
	// every path input gets the hostile values
	"sites.context": "all", "sites.hide": "all", "sites.unhide": "all", "sites.rename": "all", "sites.trash": "all",
	"sites.takeover": "all", "sites.create": "all", "sites.connect_db": "all", "sites.restore_env": "all", "sites.fix_app_url": "all",
	"env.keys": "all", "env.protect": "all", "env.unprotect": "all", "env.replace": "all",
	"sites.install": "all", "sites.which_php": "all", "sites.ready": "all", "sites.check": "all", "sites.update": "all",
	"git.status": "all", "git.hosting": "all", "git.branches": "all", "git.log": "all", "git.push": "all", "git.commit": "all",
	"git.stash": "all", "git.stash_pop": "all", "git.stash_list": "all", "git.discard": "all", "git.diff": "all", "git.fetch": "all",
	"git.pull": "all", "git.checkout": "all", "git.branch": "all", "git.pull_requests": "all",
	"worktree.list": "all", "worktree.status": "all", "worktree.branches": "all", "worktree.add": "all", "worktree.remove": "all",
	"worktree.prune": "all", "worktree.reset": "all", "share.start": "all", "projects.wp_admin_password": "all", "logs": "all",
	// a name that is a valid database name would start MySQL or PostgreSQL, so those values are left out
	"db.create": "names", "db.backup": "names", "db.credentials": "names", "db.renew_login": "all", "db.export": "names", "db.import": "names",
	"db.backups": "names", "db.restore": "names", "db.duplicate": "names", "db.empty": "names", "db.drop": "names",
	"pg.create": "names", "pg.export": "names", "pg.import": "names", "pg.backup": "names", "pg.backups": "names",
	"pg.restore": "names", "pg.duplicate": "names", "pg.empty": "names", "pg.drop": "names", "import.database": "names",
	// not called
	"open":                 "opens an app on this computer; its file has its own test, TestFileInside",
	"db.open_in":           "opens an app on this computer",
	"projects.new":         "adds the folder the person chose; names are checked in the engine's tests",
	"data.export":          "writes the file the person chose; agents need approval",
	"data.import":          "reads the file the person chose; agents need approval",
	"data.connection.save": "a SQLite file the person chose; agents need approval",
	"settings.update":      "the projects folder is the person's choice; agents need approval",
	"update.install":       "replaces the app; the updater has its own tests",
	"update.rollback":      "replaces the app; the updater has its own tests",
}

// hostileServer has one project, "shop", a git repository with links that lead outside the projects folder.
func hostileServer(t *testing.T) (s *Server, root, outside string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	tmp, err := os.MkdirTemp("", "lsh") // short: socket paths are limited to about 104 bytes
	if err != nil {
		t.Fatal(err)
	}
	if tmp, err = filepath.EvalSymlinks(tmp); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(tmp, "h")
	root, outside = filepath.Join(tmp, "sites"), filepath.Join(tmp, "outside")
	t.Setenv("LOCALSITES_HOME", home)
	t.Setenv("LOCALSITES_SECRETS", "file")
	t.Setenv("LOCALSITES_NO_BREW", "1")
	t.Setenv("LOCALSITES_TRASH_DIR", filepath.Join(home, "trash"))
	shop := filepath.Join(root, "shop")
	for _, d := range []string{shop, outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for f, text := range map[string]string{filepath.Join(outside, "secret.txt"): secretMark, filepath.Join(outside, "index.php"): secretMark,
		filepath.Join(outside, "secret-error.log"): secretMark, filepath.Join(outside, "secret-install.log"): secretMark,
		filepath.Join(shop, "index.php"): "<?php echo 1;", filepath.Join(shop, ".env"): "APP_URL=http://shop.test\n"} {
		if err := os.WriteFile(f, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", shop, "-c", "user.name=T", "-c", "user.email=t@x", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	link := func(target, name string) {
		t.Helper()
		if err := os.Symlink(target, filepath.Join(shop, name)); err != nil {
			t.Skip("links can't be made here:", err)
		}
	}
	git("init", "-q")
	link(outside, "link")
	git("add", "-A")
	git("commit", "-q", "-m", "one")
	link(filepath.Join(outside, "secret.txt"), "newlink") // not committed yet
	link(outside, "newdir")

	e, err := engine.New()
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Store.Update(func(c *config.Config) error {
		st := &c.Settings
		st.SitesRoot, st.Roots, st.FrontDoor = root, []config.Root{{Path: root, Label: "localhost"}}, "builtin"
		for _, p := range []*int{&st.ApachePort, &st.MySQLPort, &st.NginxPort, &st.HTTPPort, &st.HTTPSPort, &st.DNSPort} {
			l, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				return err
			}
			*p = l.Addr().(*net.TCPAddr).Port
			l.Close()
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.StopAll(); os.RemoveAll(tmp) })
	return &Server{E: e}, root, outside
}

func hostileValues(siteLogs, outside string) []string {
	secret := filepath.Join(outside, "secret.txt")
	up, _ := filepath.Rel(siteLogs, outside)
	return []string{up + "/secret", strings.ReplaceAll(up, "..", "....") + "/secret", // a log's name gets an ending
		"../made", "shop/../../made", filepath.Join(filepath.Dir(outside), "made"), "link/made", "", // not there yet, so it could be created ".", "..", "../outside", "../../outside/secret.txt", "shop/../../outside", "shop/../../outside/secret.txt",
		outside, secret, "link", "link/secret.txt", "newlink", "newdir", "newdir/secret.txt", "shop/link", "shop/link/secret.txt", ".git/config",
		"....//....//outside", "..\\outside", "%2e%2e/outside", "shop\x00/../../outside", "shop\n../outside", "\u202e..", "~/x", "$HOME", "`id`", ":(top)../outside",
		"-rf", "--output=" + secret, "--no-index", "*", strings.Repeat("a/", 3000), strings.Repeat("x", 9000), "\xff\xfe"}
}

// tree lists every file under dir with its contents.
func tree(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	if err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		b.WriteString(p + "\n")
		if d.Type().IsRegular() {
			c, err := os.ReadFile(p)
			b.WriteString(string(c) + "\n")
			return err
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// No name of a project, file, branch or database may reach a file outside the projects.
func TestHostilePaths(t *testing.T) {
	shared, sharedRoot, sharedOutside := hostileServer(t)
	for _, m := range Methods {
		takesPath := false
		for _, p := range m.Params {
			takesPath = takesPath || pathParams[p.Name]
		}
		how := hostileCases[m.Name]
		if takesPath && how == "" {
			t.Errorf("%s takes a name or a path but isn't in hostileCases: add it", m.Name)
		}
		if how != "all" && how != "names" {
			continue
		}
		t.Run(m.Name, func(t *testing.T) {
			s, root, outside := shared, sharedRoot, sharedOutside
			for _, p := range m.Params { // these reach the project itself, and may change it
				if how == "all" && pathParams[p.Name] && p.Name != "folder" {
					s, root, outside = hostileServer(t)
					break
				}
			}
			around := filepath.Dir(root)
			before := tree(t, outside)
			for _, v := range hostileValues(s.E.P.SiteLogs, outside) {
				if how == "names" && config.ValidDatabaseName(v) {
					continue
				}
				for _, target := range m.Params { // one hostile input at a time, the others as they should be
					if !pathParams[target.Name] {
						continue
					}
					body := map[string]any{}
					for _, p := range m.Params {
						switch {
						case p.Name == target.Name && p.Type == "array":
							body[p.Name] = []string{v}
						case p.Name == target.Name, how == "names" && pathParams[p.Name]:
							body[p.Name] = v
						case p.Name == "folder":
							body["folder"] = "shop"
						case p.Name == "message":
							body["message"] = "m"
						case p.Name == "source":
							body["source"] = "mamp"
						case p.Name == "install" || p.Name == "copy_env":
							body[p.Name] = false
						}
					}
					kinds := []string{""}
					if m.Name == "logs" {
						kinds = []string{"site-error", "site-access", "site-php", "site-app", "site-install", "addon", "addon-install"}
					}
					for _, k := range kinds {
						if k != "" {
							body["kind"] = k
						}
						raw, _ := json.Marshal(body)
						res, err := s.call(m.Name, "test", raw)
						out, _ := json.Marshal(res)
						if err != nil {
							out = append(out, err.Error()...)
						}
						if strings.Contains(string(out), secretMark) {
							t.Errorf("%s %.200s: the answer holds a file from outside the projects: %.400s", m.Name, raw, out)
						}
						if now := tree(t, outside); now != before {
							t.Fatalf("%s %.200s changed files outside the projects:\n%.600s", m.Name, raw, now)
						}
						if ents, _ := os.ReadDir(around); len(ents) != 3 { // h, outside, sites
							t.Fatalf("%s %.200s made a file next to the projects folder: %v", m.Name, raw, ents)
						}
					}
				}
			}
		})
	}
	for name := range hostileCases {
		if _, ok := FindMethod(name); !ok {
			t.Errorf("hostileCases has %s, which is no longer a method", name)
		}
	}
}

// Whatever an agent sends, reading it must not crash the service.
func FuzzRequestBody(f *testing.F) {
	for _, s := range []string{`{}`, `{"folder":"shop"}`, `{"Folder":"x","command":"y"}`, `{"no_backup":true}`, `{"connection":{"id":1}}`, `[`, `null`, `{"pr":1e99}`, `{"files":[null]}`} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		if !plainFields(body) || withoutBackup(body) {
			return
		}
		for _, m := range Methods {
			needsApproval(false, m.Name, body)
		}
		s := &Server{}
		_, _ = s.call("no-such-method", "test", body)
	})
}
