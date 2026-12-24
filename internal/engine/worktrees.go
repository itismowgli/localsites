package engine

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/localsites/localsites/internal/config"
	"github.com/localsites/localsites/internal/gitops"
	"github.com/localsites/localsites/internal/services"
)

// Git worktrees: every worktree of a project is its own site at <branch>.<project address>, with the
// project's settings. Sites() lists them; they are made and removed here.

type worktree struct {
	Name, Path, Branch string
	Missing            bool // the folder is gone (git worktree prune forgets it)
	PR                 int  // made from this pull request
}

// prFile, in git's own folder for a worktree, marks one made from a pull request. It stays right when the
// project is renamed or LocalSites' settings are lost, and goes when the worktree does.
const prFile = "localsites-pull-request"

// pullRequestOf reads prFile: the number of the pull request, or 0. It is read from the project's side (admin),
// which still works when the worktree's own link to the project is broken.
func pullRequestOf(admin string) int {
	b, err := os.ReadFile(filepath.Join(admin, prFile))
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if n, _ := strconv.Atoi(string(b)); n > 0 {
		return n
	}
	return -1 // marked, but unreadable: still not the project's own code
}

// prEntry is the saved entry of a pull request's worktree. bare leaves out the project's variables and database.
func prEntry(createdBy string, enabled, bare bool) config.Site {
	s := config.Site{WorktreeCreatedBy: createdBy, PerField: true, Enabled: enabled}
	if bare {
		s.Overrides = []string{"database", "env_vars"} // both empty
	}
	return s
}

// PullRequestCode: does a change to this project, or one that uses these branches, work with a pull request's code?
func (e *Engine) PullRequestCode(folder string, refs ...string) bool {
	s, err := e.site(folder)
	if err != nil {
		return false
	}
	return s.PullRequest != 0 || slices.ContainsFunc(refs, func(r string) bool { return r != "" && gitops.FromPullRequest(s.Path, r) })
}

// worktreesOf lists the linked worktrees of a git project by reading its .git folder (no git process:
// Sites() runs often). Worktrees whose folder is gone are left out.
func worktreesOf(main string) []worktree { return readWorktrees(main, false) }

func readWorktrees(main string, withMissing bool) []worktree {
	gitDir := filepath.Join(main, ".git")
	if st, err := os.Lstat(gitDir); err != nil || !st.IsDir() {
		return nil
	}
	entries, _ := os.ReadDir(filepath.Join(gitDir, "worktrees"))
	var out []worktree
	for _, de := range entries {
		admin := filepath.Join(gitDir, "worktrees", de.Name())
		b, err := os.ReadFile(filepath.Join(admin, "gitdir"))
		if err != nil {
			continue
		}
		dir := filepath.Dir(strings.TrimSpace(string(b))) // the file holds <worktree>/.git
		if !filepath.IsAbs(dir) || (!isDir(dir) && !withMissing) {
			continue
		}
		w := worktree{Name: filepath.Base(dir), Path: dir, Missing: !isDir(dir), PR: pullRequestOf(admin)}
		if h, err := os.ReadFile(filepath.Join(admin, "HEAD")); err == nil {
			head := strings.TrimSpace(string(h))
			if strings.HasPrefix(head, "ref: refs/heads/") {
				w.Branch = strings.TrimPrefix(head, "ref: refs/heads/")
			} else if len(head) >= 7 {
				w.Branch = head[:7] // detached
			}
		}
		out = append(out, w)
	}
	return out
}

// gitFolder is git's own folder for the linked worktree in dir ("" when dir isn't one).
func gitFolder(dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, ".git"))
	p := strings.TrimSpace(strings.TrimPrefix(string(b), "gitdir:"))
	if err != nil || !strings.HasPrefix(string(b), "gitdir:") {
		return ""
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(dir, p)
	}
	return p
}

// mainOf is the folder of the project a linked worktree belongs to ("" when dir isn't a worktree).
func mainOf(dir string) string {
	p := gitFolder(dir)
	i := strings.LastIndex(filepath.ToSlash(p), "/.git/worktrees/")
	if i < 0 {
		return ""
	}
	return filepath.FromSlash(filepath.ToSlash(p)[:i])
}

// inheritFrom gives a worktree the settings of its project (not the dev-server port or a Valet takeover).
func inheritFrom(parent SiteView, branch string) config.Site {
	s := parent.Site
	s.Port, s.TakeOver, s.ManagedBy = 0, false, ""
	s.SecretID, s.SecretNames = "", nil // protectedValues reads them from the project
	s.EnvVars, s.PHPIni = maps.Clone(s.EnvVars), maps.Clone(s.PHPIni)
	s.Domain = config.Slug(branch) + "." + parent.Domain
	return s
}

// worktreeOverridden: does a worktree's saved copy differ from what it would inherit from its project?
// Switching it on or off, and the notes worktree.add keeps (including its database), don't count.
func worktreeOverridden(saved config.Site, parent SiteView, branch string) bool {
	inh := inheritFrom(parent, branch)
	saved.Enabled, saved.WorktreeCreatedBy, saved.WorktreeDBCopy, saved.Database = inh.Enabled, inh.WorktreeCreatedBy, inh.WorktreeDBCopy, inh.Database
	for _, s := range []*config.Site{&saved, &inh} {
		if len(s.EnvVars) == 0 {
			s.EnvVars = nil
		}
		if len(s.PHPIni) == 0 {
			s.PHPIni = nil
		}
	}
	return !reflect.DeepEqual(saved, inh)
}

// overrideFields are the settings a worktree can override one by one (the names of a site update).
var overrideFields = []string{"domain", "php", "docroot", "db_server", "database", "kind", "command", "port", "env_vars", "php_ini", "xdebug", "web_server"}

// applyOverrides lays the fields a worktree overrides over what it inherits. Switching on or off and
// the notes worktree.add keeps always come from the saved entry.
func applyOverrides(inh config.Site, saved config.Site) config.Site {
	inh.Enabled, inh.WorktreeCreatedBy, inh.WorktreeDBCopy = saved.Enabled, saved.WorktreeCreatedBy, saved.WorktreeDBCopy
	if saved.Database != "" && saved.WorktreeDBCopy != "" && saved.Database == saved.WorktreeDBCopy {
		inh.Database = saved.Database // the copy worktree.add made for it, unless overridden below
	}
	inh.PerField, inh.Overrides = true, slices.Clone(saved.Overrides)
	for _, f := range saved.Overrides {
		switch f {
		case "domain":
			inh.Domain = saved.Domain
		case "php":
			inh.PHP = saved.PHP
		case "docroot":
			inh.Docroot = saved.Docroot
		case "db_server":
			inh.DBServer = saved.DBServer
		case "database":
			inh.Database = saved.Database
		case "kind":
			inh.Kind = saved.Kind
		case "command":
			inh.Command = saved.Command
		case "port":
			inh.Port = saved.Port
		case "env_vars":
			inh.EnvVars = maps.Clone(saved.EnvVars)
		case "php_ini":
			inh.PHPIni = maps.Clone(saved.PHPIni)
		case "xdebug":
			inh.Xdebug = saved.Xdebug
		case "web_server":
			inh.Server = saved.Server
		}
	}
	return inh
}

// diffFields names the fields of a saved full copy that differ from what the worktree would inherit.
func diffFields(saved, inh config.Site) []string {
	same := map[string]bool{
		"domain": saved.Domain == inh.Domain, "php": saved.PHP == inh.PHP, "docroot": saved.Docroot == inh.Docroot,
		"db_server": saved.DBServer == inh.DBServer, "database": saved.Database == inh.Database || saved.Database != "" && saved.Database == saved.WorktreeDBCopy, "kind": saved.Kind == inh.Kind,
		"command": saved.Command == inh.Command, "port": saved.Port == inh.Port, "xdebug": saved.Xdebug == inh.Xdebug, "web_server": saved.Server == inh.Server,
		"env_vars": len(saved.EnvVars) == 0 && len(inh.EnvVars) == 0 || reflect.DeepEqual(saved.EnvVars, inh.EnvVars),
		"php_ini":  len(saved.PHPIni) == 0 && len(inh.PHPIni) == 0 || reflect.DeepEqual(saved.PHPIni, inh.PHPIni),
	}
	var out []string
	for _, f := range overrideFields {
		if !same[f] {
			out = append(out, f)
		}
	}
	return out
}

// worktreeOverrides: the fields cur overrides after patch p is saved (what it overrode before, plus what p sets).
func (e *Engine) worktreeOverrides(cur SiteView, all []SiteView, p SitePatch) []string {
	have := cur.Overrides
	if cur.Saved && !cur.PerField { // an older full copy: its overrides are what differs from the project
		for _, o := range all {
			if o.Folder == cur.WorktreeOf {
				have = diffFields(cur.Site, inheritFrom(o, cur.Branch))
			}
		}
	}
	set := map[string]bool{"domain": p.Domain != nil, "php": p.PHP != nil, "docroot": p.Docroot != nil, "db_server": p.DBServer != nil,
		"database": p.Database != nil, "kind": p.Kind != nil, "command": p.Command != nil, "port": p.Port != nil,
		"env_vars": p.EnvVars != nil, "php_ini": p.PHPIni != nil, "xdebug": p.Xdebug != nil, "web_server": p.Server != nil}
	var out []string
	for _, f := range overrideFields {
		if set[f] || slices.Contains(have, f) {
			out = append(out, f)
		}
	}
	return out
}

// WorktreeInfo is one worktree of a project.
type WorktreeInfo struct {
	Folder string `json:"folder"`
	Branch string `json:"branch"`
	Path   string `json:"path"`
	Domain string `json:"domain"`
	URL    string `json:"url,omitempty"`
}

// WorktreeList lists the worktrees of a project (given a worktree, those of its project).
func (e *Engine) WorktreeList(folder string) ([]WorktreeInfo, error) {
	all := e.Sites()
	s, err := e.site(folder)
	if err != nil {
		return nil, err
	}
	if s.WorktreeOf != "" {
		s.Folder = s.WorktreeOf
	}
	out := []WorktreeInfo{}
	for _, w := range all {
		if w.WorktreeOf == s.Folder {
			out = append(out, WorktreeInfo{Folder: w.Folder, Branch: w.Branch, Path: w.Path, Domain: w.Domain, URL: w.URL})
		}
	}
	return out, nil
}

// WorktreeAddOptions are the choices of WorktreeAdd.
type WorktreeAddOptions struct {
	Base      string // where a new branch starts (default: the current commit)
	NoEnv     bool   // don't copy the project's .env
	NoInstall bool   // don't install Composer/npm packages
	Database  string // "share" (default) or "copy"
	PR        int    // check out this GitHub pull request instead of a branch
	Enabled   bool   // pull requests only: serve it at once (other worktrees are on when their project is)
	CreatedBy string // the API client that asked (recorded)
}

// WorktreeStep is one thing WorktreeAdd did (or tried).
type WorktreeStep struct {
	Step   string `json:"step"` // worktree | env | database | install
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// WorktreeAddResult is what worktree.add returns.
type WorktreeAddResult struct {
	Log    []string       `json:"log"`
	Folder string         `json:"folder"` // the new worktree's id, e.g. shop@feature-x
	URL    string         `json:"url"`    // its address when it is switched on, else ""
	Steps  []WorktreeStep `json:"steps"`
}

// parentOf resolves a project or one of its worktrees to the project.
func parentOf(all []SiteView, folder string) (SiteView, error) {
	var found *SiteView
	for i := range all {
		if all[i].Folder == folder {
			found = &all[i]
		}
	}
	if found == nil {
		return SiteView{}, fmt.Errorf("no project folder named %q", folder)
	}
	if found.WorktreeOf == "" {
		return *found, nil
	}
	for _, s := range all {
		if s.Folder == found.WorktreeOf {
			return s, nil
		}
	}
	return SiteView{}, errors.New("the project of this worktree isn't listed")
}

// WorktreeAdd checks a branch out into <projects folder>/.worktrees/<project>/<branch> (hidden, so it
// isn't listed twice) and serves it at <branch>.<project address>. A remote ref (origin/feature-x) gets a
// local branch that tracks it.
//
// With o.PR the branch is pr-<number>, fetched from GitHub. That is often a stranger's code, so the site is
// saved as off before its folder exists, and without .env it gets none of the project's variables either.
func (e *Engine) WorktreeAdd(folder, branch string, o WorktreeAddOptions) (WorktreeAddResult, error) {
	var res WorktreeAddResult
	s, err := e.site(folder)
	if err != nil {
		return res, err
	}
	branch = strings.TrimSpace(branch)
	if o.PR != 0 {
		if branch != "" {
			return res, errors.New("choose a branch or a pull request, not both")
		}
		branch = fmt.Sprintf("pr-%d", o.PR)
	} else {
		for b, n := range gitops.PullRequestBranches(s.Path) {
			if strings.EqualFold(b, branch) || strings.EqualFold(b, o.Base) { // a Mac's disk takes PR-7 for pr-7
				return res, fmt.Errorf("the branch %s is pull request #%d. Open it by its number (#%d)", b, n, n)
			}
		}
	}
	if o.Database == "" {
		o.Database = "share"
	}
	if o.Database != "share" && o.Database != "copy" {
		return res, errors.New(`database must be "share" or "copy"`)
	}
	if st, err := os.Lstat(filepath.Join(s.Path, ".git")); err != nil || !st.IsDir() {
		return res, errors.New("worktrees can be added to a project with its own git repository, not to a worktree or a folder without one")
	}
	if s.Installing {
		return res, errors.New("wait for the install to finish first")
	}
	// The folder is named after the branch that gets checked out (a remote ref becomes its short name)
	dirName := branch
	if !gitopsLocalBranch(s.Path, branch) {
		if _, short, ok := strings.Cut(branch, "/"); ok && gitopsRemoteBranch(s.Path, branch) {
			dirName = short
		}
	}
	path := filepath.Join(filepath.Dir(s.Path), ".worktrees", s.Name, config.Slug(dirName))
	id := s.Folder + "@" + filepath.Base(path)
	entry := config.Site{WorktreeCreatedBy: o.CreatedBy}
	if o.PR != 0 {
		entry = prEntry(o.CreatedBy, o.Enabled, o.NoEnv)
	}
	used, err := e.makeWorktree(s.Path, path, id, branch, o, entry)
	if err != nil {
		return res, err
	}
	step := func(name string, ok bool, detail string) {
		res.Steps = append(res.Steps, WorktreeStep{Step: name, OK: ok, Detail: detail})
	}
	e.Apply() // lists the new site and serves it
	w, err := e.site(id)
	if err != nil {
		return res, errors.New("the worktree was created at " + path + " but LocalSites doesn't list it")
	}
	res.Folder, res.URL = id, w.URL
	res.Log = append(res.Log, "Created a worktree for "+used+" at "+path)
	step("worktree", true, "Checked out "+used+" at "+path)
	if w.Enabled {
		res.Log = append(res.Log, "Open it at "+w.URL)
	} else {
		res.Log = append(res.Log, "Its address is "+w.Domain+" (switch it on to serve it)")
	}

	// .env
	switch envFile := filepath.Join(path, ".env"); {
	case o.NoEnv:
		step("env", false, "skipped: not asked for")
	case exists(envFile):
		step("env", true, "the branch carries its own .env")
	default:
		b, err := config.ReadProjectFile(filepath.Join(s.Path, ".env"))
		if err != nil {
			step("env", false, s.Name+" has no .env to copy")
		} else if err := writeFileAtomic(envFile, []byte(withAppURL(string(b), "https://"+w.Domain))); err != nil {
			step("env", false, err.Error())
		} else {
			res.Log = append(res.Log, "Copied .env from "+s.Name)
			step("env", true, "Copied .env from "+s.Name+" with APP_URL https://"+w.Domain)
		}
	}

	// database
	if o.Database == "copy" {
		ok, detail := e.worktreeCopyDB(s, id, path, used, entry)
		step("database", ok, detail)
		if ok {
			res.Log = append(res.Log, detail)
		} else {
			res.Log = append(res.Log, "The database was not copied: "+detail)
		}
	} else if o.PR != 0 && o.NoEnv {
		step("database", false, "skipped: without .env it has no database settings")
	} else {
		detail := "It shares the database of " + s.Name
		if db, _ := parentDB(s); db != "" {
			detail = "It shares the database " + db + " with " + s.Name + ", so changes made on this branch reach both"
		}
		res.Log = append(res.Log, detail)
		step("database", true, detail)
	}

	// packages: what InstallDeps would run (Node for an app or a project without composer.json, else Composer)
	node := exists(filepath.Join(path, "package.json")) && (w.Runtime == "app" || !exists(filepath.Join(path, "composer.json")))
	switch {
	case o.NoInstall:
		step("install", false, "skipped: not asked for")
	case !node && exists(filepath.Join(path, "composer.json")) && isDir(filepath.Join(s.Path, "vendor")) && !isDir(filepath.Join(path, "vendor")),
		node && isDir(filepath.Join(s.Path, "node_modules")) && !isDir(filepath.Join(path, "node_modules")):
		what := map[bool]string{true: "npm", false: "Composer"}[node]
		if _, err := e.InstallDeps(id); err != nil {
			step("install", false, err.Error())
		} else {
			res.Log = append(res.Log, "Installing "+what+" packages in the background")
			step("install", true, "Installing "+what+" packages in the background")
		}
	default:
		step("install", false, "nothing to install")
	}
	if w, err := e.site(id); err == nil {
		res.URL = w.URL
	}
	return res, nil
}

func gitopsLocalBranch(dir, name string) bool {
	return gitops.RefExists(dir, "refs/heads/"+name)
}

func gitopsRemoteBranch(dir, name string) bool {
	return gitops.RefExists(dir, "refs/remotes/"+name)
}

// parentDB is the database a project uses (its saved one, else the one in .env) and whether that is PostgreSQL.
func parentDB(s SiteView) (name string, pg bool) {
	name = s.Database
	if name == "" && s.Env != nil {
		name = s.Env.Database
	}
	if _, vals, err := readEnv(filepath.Join(s.Path, ".env")); err == nil {
		switch strings.ToLower(vals["DB_CONNECTION"]) {
		case "pgsql", "postgres", "postgresql":
			pg = true
		}
	}
	return name, pg
}

// envIsAddonPG checks that a project's .env points at LocalSites' own PostgreSQL: a database with the same
// name on another server must not be mistaken for it.
func envIsAddonPG(path string, port int) error {
	_, vals, err := readEnv(filepath.Join(path, ".env"))
	if err != nil {
		return err
	}
	host, p := vals["DB_HOST"], vals["DB_PORT"]
	if p == "" {
		p = "5432"
	}
	local := host == "" || host == "localhost" || host == "127.0.0.1" || host == "::1"
	if !local || p != strconv.Itoa(port) {
		return fmt.Errorf("only databases in LocalSites' PostgreSQL (127.0.0.1:%d) can be copied; .env uses %s:%s", port, cmp.Or(host, "localhost"), p)
	}
	return nil
}

// dbCopyName is <db>_<branch> (at most 63 characters, PostgreSQL's limit; MySQL allows 64), made unique with a number when taken.
func dbCopyName(db, branch string, taken func(string) bool) string {
	name := db + "_" + strings.ReplaceAll(config.Slug(branch), "-", "_")
	for n := 1; ; n++ {
		extra := ""
		if n > 1 {
			extra = fmt.Sprintf("_%d", n)
		}
		cand := name
		if len(cand)+len(extra) > 63 {
			cand = cand[:63-len(extra)]
		}
		if cand += extra; !taken(cand) {
			return cand
		}
	}
}

// worktreeCopyDB copies the project's database for a worktree, points its .env at the copy and records it.
func (e *Engine) worktreeCopyDB(parent SiteView, id, path, branch string, entry config.Site) (bool, string) {
	db, pg := parentDB(parent)
	wp, err := wpCopyPlan(parent, path, e.Store.Get().Settings.MySQLPort)
	if err != nil {
		return false, err.Error()
	}
	if wp != nil && len(entry.Overrides) > 0 { // a pull request without the project's secrets: wp-config.php may hold others
		if wp.sample, err = config.ReadProjectFile(filepath.Join(parent.Path, "wp-config-sample.php")); err != nil {
			return false, "wp-config-sample.php is missing, so LocalSites can't write a wp-config.php without the project's own keys"
		}
	}
	if wp != nil { // what WordPress really uses
		db, pg = wp.database, false
	}
	if db == "" {
		return false, parent.Name + " has no database (none saved, none in .env)"
	}
	var newName string
	if pg {
		port, err := e.pgPort()
		if err != nil {
			return false, err.Error()
		}
		if err := envIsAddonPG(parent.Path, port); err != nil {
			return false, err.Error()
		}
		list, err := e.PGDatabases()
		if err != nil {
			return false, err.Error()
		}
		newName = dbCopyName(db, branch, func(n string) bool {
			return slices.ContainsFunc(list, func(d PGDatabase) bool { return d.Name == n })
		})
		if _, err := e.PGDuplicate(db, newName); err != nil {
			return false, err.Error()
		}
		if err := e.setWorktreeEnvDB(id, path, newName); err != nil {
			e.recordDBCopy(id, entry, newName)
			return true, fmt.Sprintf("Copied database %s to %s (%v)", db, newName, err)
		}
	} else {
		if parent.DBServer != config.DBLocalSites {
			return false, "only LocalSites' MySQL (or PostgreSQL) databases can be copied; " + parent.Name + " uses " + parent.DBServer
		}
		if err := e.checkDB(db); err != nil {
			return false, err.Error()
		}
		list, err := e.Databases()
		if err != nil {
			return false, err.Error()
		}
		newName = dbCopyName(db, branch, func(n string) bool {
			for _, d := range list {
				if d.Name == n || services.UserFor(d.Name) == services.UserFor(n) {
					return true
				}
			}
			return false
		})
		if _, err := e.DuplicateDatabase(db, newName); err != nil {
			return false, err.Error()
		}
		e.recordDBCopy(id, entry, newName)
		if wp != nil {
			note, err := e.wpFinishCopy(wp, parent, id, path, newName)
			if err != nil {
				return true, fmt.Sprintf("Copied database %s to %s, but the worktree doesn't use it yet and has no database: %v", db, newName, err)
			}
			e.Apply() // with a wp-config.php it is a WordPress site
			return true, fmt.Sprintf("Copied database %s to %s%s", db, newName, note)
		}
		if _, err := e.ConnectDatabase(id, newName); err != nil { // backs up .env, writes the copy's own login
			return true, fmt.Sprintf("Copied database %s to %s (.env not changed: %v)", db, newName, err)
		}
	}
	e.recordDBCopy(id, entry, newName) // ConnectDatabase saved every setting; keep only the database and notes
	return true, fmt.Sprintf("Copied database %s to %s", db, newName)
}

// makeWorktree makes the folder, with its entry saved first: a pull request must never be served on the
// project's settings, not even until the entry is there.
func (e *Engine) makeWorktree(main, path, id, branch string, o WorktreeAddOptions, entry config.Site) (string, error) {
	e.wtMu.Lock()
	defer e.wtMu.Unlock()
	if _, err := os.Lstat(path); err == nil {
		return "", fmt.Errorf("%s already exists", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	if o.PR != 0 {
		if err := gitops.FetchPR(main, o.PR); err != nil {
			return "", err
		}
	}
	if err := e.Store.Update(func(c *config.Config) error { c.Sites[id] = &entry; return nil }); err != nil {
		return "", err
	}
	forget := func() { _ = e.Store.Update(func(c *config.Config) error { delete(c.Sites, id); return nil }) }
	used, err := gitops.WorktreeAdd(main, path, branch, o.Base)
	if err != nil {
		forget()
		return "", err
	}
	if o.PR != 0 {
		if err := os.WriteFile(filepath.Join(gitFolder(path), prFile), []byte(strconv.Itoa(o.PR)), 0o600); err != nil {
			if rerr := gitops.WorktreeRemove(main, path, true); rerr == nil {
				forget()
			}
			return "", err
		}
	}
	return used, nil
}

// recordDBCopy saves the worktree's database copy with the entry it was made with, leaving every other
// setting inherited.
func (e *Engine) recordDBCopy(id string, entry config.Site, db string) {
	entry.WorktreeDBCopy, entry.Database = db, db
	_ = e.Store.Update(func(c *config.Config) error {
		if cur := c.Sites[id]; entry.PerField && cur != nil {
			entry.Enabled = cur.Enabled // switched meanwhile
		}
		c.Sites[id] = &entry
		return nil
	})
}

// setWorktreeEnvDB points a worktree's .env database name at name (a PostgreSQL copy shares the login),
// after backing the file up like connect-db does.
func (e *Engine) setWorktreeEnvDB(id, path, name string) error {
	e.envMu.Lock()
	defer e.envMu.Unlock()
	info := projectEnv(path, e.envBackupDir(id))
	if info == nil {
		return errors.New("no .env with database settings to update")
	}
	orig, err := os.ReadFile(info.File)
	if err != nil {
		return err
	}
	out, ok := setEnvValue(orig, envKeys[info.Style]["database"], name)
	if !ok {
		return errors.New("no database name in .env")
	}
	dir := e.envBackupDir(id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	s, _ := e.site(id) // not listed yet: the name then says nothing, and undo leaves the server alone
	if err := os.WriteFile(filepath.Join(dir, envBackupName(s)), orig, 0o600); err != nil {
		return err
	}
	return writeFileAtomic(info.File, out)
}

// withAppURL sets APP_URL in .env text.
func withAppURL(env, url string) string {
	lines := strings.Split(env, "\n")
	for i, l := range lines {
		if strings.HasPrefix(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(l), "export ")), "APP_URL=") {
			lines[i] = "APP_URL=" + url
		}
	}
	return strings.Join(lines, "\n")
}

// WorktreeRemoveOptions are the choices of WorktreeRemove.
type WorktreeRemoveOptions struct {
	Force          bool // remove even with uncommitted changes; delete a branch that isn't merged
	DeleteBranch   bool // also delete the branch (git branch -d, or -D with Force)
	DeleteDatabase bool // also delete the database worktree.add copied for it (backed up first)
}

// WorktreeRemove removes a worktree's folder and site. The branch and every database stay unless asked.
func (e *Engine) WorktreeRemove(folder string, o WorktreeRemoveOptions) ([]string, error) {
	s, ok := e.siteByFolder(folder)
	if !ok {
		return nil, errors.New("unknown project")
	}
	parent, pok := e.siteByFolder(s.WorktreeOf)
	if s.WorktreeOf == "" || !pok {
		return nil, errors.New("this project is not a git worktree")
	}
	if s.Installing {
		return nil, errors.New("wait for the install to finish first")
	}
	_, pg := parentDB(s) // read before the folder goes: which server its database copy is on
	if !exists(filepath.Join(s.Path, ".env")) {
		_, pg = parentDB(parent)
	}
	e.stopSite(s)
	if err := gitops.WorktreeRemove(parent.Path, realPath(s.Path), o.Force); err != nil {
		e.Apply() // starts the dev server again
		return nil, err
	}
	// Tidy the folders worktree.add made (.worktrees/<project>); os.Remove leaves them if anything else is inside
	if dir := filepath.Dir(realPath(s.Path)); filepath.Base(filepath.Dir(dir)) == ".worktrees" {
		_ = os.Remove(dir)
		_ = os.Remove(filepath.Dir(dir))
	}
	_ = e.Store.Update(func(c *config.Config) error { delete(c.Sites, folder); return nil })
	e.Apply()
	log := []string{"Removed the worktree " + s.Name}
	if o.DeleteBranch && s.Branch != "" {
		if err := gitops.DeleteBranch(parent.Path, s.Branch, o.Force); err != nil {
			log = append(log, "Kept the branch "+s.Branch+": "+err.Error())
		} else {
			log = append(log, "Deleted the branch "+s.Branch)
		}
	} else {
		log = append(log, "The branch "+s.Branch+" is untouched")
	}
	switch db := s.WorktreeDBCopy; {
	case o.DeleteDatabase && db != "":
		var err error
		var l []string
		if pg {
			l, err = e.PGDrop(db)
		} else {
			l, err = e.DropDatabase(db)
		}
		if err != nil {
			log = append(log, "Kept the database "+db+": "+err.Error())
		} else {
			log = append(log, l...)
		}
	case o.DeleteDatabase:
		log = append(log, "No database was copied for this worktree, so none was deleted")
	case db != "":
		log = append(log, "The database "+db+" made for it is untouched")
	default:
		log = append(log, "The databases are untouched")
	}
	return log, nil
}

// WorktreePrune forgets worktrees whose folders were deleted by hand: git's records and LocalSites' saved settings.
func (e *Engine) WorktreePrune(folder string) ([]string, error) {
	parent, err := parentOf(e.Sites(), folder)
	if err != nil {
		return nil, err
	}
	if err := gitops.WorktreePrune(parent.Path); err != nil {
		return nil, err
	}
	e.wtMu.Lock()
	live := map[string]bool{}
	for _, w := range worktreesOf(parent.Path) {
		live[parent.Folder+"@"+w.Name] = true
	}
	var gone []string
	_ = e.Store.Update(func(c *config.Config) error {
		for id := range c.Sites {
			if strings.HasPrefix(id, parent.Folder+"@") && !live[id] {
				gone = append(gone, id)
				delete(c.Sites, id)
			}
		}
		return nil
	})
	e.wtMu.Unlock()
	sort.Strings(gone)
	e.Apply()
	if len(gone) == 0 {
		return []string{"Nothing to clean up: every worktree of " + parent.Name + " still has its folder"}, nil
	}
	return []string{"Forgot " + strings.Join(gone, ", ") + " (the folders were gone)"}, nil
}

// resetEntry is what a full reset leaves saved: switching on or off is the worktree's own switch, so it is
// kept (PerField with no overrides follows the project in everything else), and so are the notes.
func resetEntry(s SiteView) *config.Site {
	if s.PullRequest != 0 { // what was held back stays held back; one setting can still be reset by name
		e := prEntry(s.WorktreeCreatedBy, s.Enabled, slices.Contains(s.Overrides, "env_vars"))
		e.WorktreeDBCopy, e.Database = s.WorktreeDBCopy, s.WorktreeDBCopy
		return &e
	}
	return &config.Site{PerField: true, Enabled: s.Enabled, WorktreeCreatedBy: s.WorktreeCreatedBy, WorktreeDBCopy: s.WorktreeDBCopy, Database: s.WorktreeDBCopy}
}

// WorktreeReset deletes a worktree's saved settings so it follows its project again. Who made it and the
// database made for it are kept (the .env still points at that database).
func (e *Engine) WorktreeReset(folder, field string) ([]string, error) {
	s, ok := e.siteByFolder(folder)
	if !ok {
		return nil, errors.New("unknown project")
	}
	if s.WorktreeOf == "" {
		return nil, errors.New("this project is not a git worktree")
	}
	if !s.Saved {
		return []string{s.Name + " already follows its project's settings"}, nil
	}
	if field != "" { // clear one override: that field follows the project again
		if !slices.Contains(overrideFields, field) {
			return nil, errors.New("unknown setting: " + field)
		}
		all := e.Sites()
		have := s.Overrides
		if !s.PerField {
			for _, o := range all {
				if o.Folder == s.WorktreeOf {
					have = diffFields(s.Site, inheritFrom(o, s.Branch))
				}
			}
		}
		if !slices.Contains(have, field) {
			return []string{s.Name + " doesn't override that setting"}, nil
		}
		keep := slices.DeleteFunc(slices.Clone(have), func(f string) bool { return f == field })
		_ = e.Store.Update(func(c *config.Config) error {
			cp := s.Site
			cp.PerField, cp.Overrides = true, keep
			putSite(c, folder, &cp)
			return nil
		})
		return append([]string{s.Name + " follows its project's " + strings.ReplaceAll(field, "_", " ") + " again"}, e.Apply()...), nil
	}
	_ = e.Store.Update(func(c *config.Config) error {
		c.Sites[folder] = resetEntry(s)
		return nil
	})
	return append([]string{s.Name + " follows its project's settings again"}, e.Apply()...), nil
}

// WorktreeState is the git state of one worktree (worktree.status).
type WorktreeState struct {
	ID         string   `json:"id"`
	Branch     string   `json:"branch"`
	Path       string   `json:"path"`
	Domain     string   `json:"domain"`
	URL        string   `json:"url,omitempty"`
	Enabled    bool     `json:"enabled"`
	Ahead      int      `json:"ahead"`  // commits on this branch that the project's branch lacks
	Behind     int      `json:"behind"` // commits on the project's branch that this one lacks
	Base       string   `json:"base"`   // the project's current branch ("" when detached)
	Dirty      int      `json:"dirty"`  // changed files
	DirtyFiles []string `json:"dirty_files"`
	Unpushed   int      `json:"unpushed"` // commits not on its upstream; -1 without one
	Merged     bool     `json:"merged"`   // fully in base, and nothing uncommitted
	LastCommit string   `json:"last_commit,omitempty"`
	CreatedBy  string   `json:"created_by"`
	Missing    bool     `json:"missing"` // the folder is gone: worktree.prune forgets it
	Error      string   `json:"error,omitempty"`
}

// WorktreeStatus reports on every worktree of a project (given a worktree, those of its project).
func (e *Engine) WorktreeStatus(folder string) ([]WorktreeState, error) {
	all := e.Sites()
	parent, err := parentOf(all, folder)
	if err != nil {
		return nil, err
	}
	byID := map[string]SiteView{}
	for _, s := range all {
		byID[s.Folder] = s
	}
	base := gitops.CurrentBranch(parent.Path)
	baseRef := base
	if base == "" {
		baseRef, _ = gitops.Head(parent.Path)
	}
	saved := e.Store.Get().Sites
	wts := readWorktrees(parent.Path, true)
	out := make([]WorktreeState, len(wts))
	var wg sync.WaitGroup
	for i, w := range wts {
		id := parent.Folder + "@" + w.Name
		st := WorktreeState{ID: id, Branch: w.Branch, Path: w.Path, Base: base, DirtyFiles: []string{}, Unpushed: -1, Missing: w.Missing,
			Domain: config.Slug(w.Branch) + "." + parent.Domain}
		if cfgSite := saved[id]; cfgSite != nil {
			st.CreatedBy = cfgSite.WorktreeCreatedBy
		}
		if v, ok := byID[id]; ok {
			st.Domain, st.URL, st.Enabled, st.CreatedBy = v.Domain, v.URL, v.Enabled, v.CreatedBy
		}
		out[i] = st
		if w.Missing {
			continue
		}
		wg.Add(1)
		go func(st *WorktreeState) {
			defer wg.Done()
			fail := func(err error) {
				if err != nil && st.Error == "" {
					st.Error = err.Error()
				}
			}
			var err error
			if st.Ahead, st.Behind, err = gitops.AheadBehind(st.Path, baseRef, "HEAD"); err != nil {
				fail(err)
			}
			files, err := gitops.Changed(st.Path)
			fail(err)
			st.Dirty = len(files)
			st.DirtyFiles = append(st.DirtyFiles, files[:min(len(files), 20)]...)
			st.Unpushed = gitops.Unpushed(st.Path)
			st.LastCommit = gitops.LastCommit(st.Path)
			st.Merged = err == nil && st.Error == "" && st.Dirty == 0 && gitops.IsAncestor(st.Path, "HEAD", baseRef)
		}(&out[i])
	}
	wg.Wait()
	return out, nil
}

// WorktreeBranch is a branch a worktree could be made for.
type WorktreeBranch struct {
	Name     string `json:"name"` // for display: origin/ is left off remote branches
	Ref      string `json:"ref"`  // what to give worktree.add
	Remote   bool   `json:"remote"`
	Current  bool   `json:"current"`   // checked out in the project itself
	HasLocal bool   `json:"has_local"` // a remote branch that also exists as a local branch
	Worktree string `json:"worktree"`  // id of the worktree that has it, or ""
	Subject  string `json:"subject"`
	When     string `json:"when"`
}

// WorktreeBranches lists the branches of a project and which of them already have a worktree. It does
// not fetch: remote branches are as of the last git fetch.
func (e *Engine) WorktreeBranches(folder string) (map[string]any, error) {
	parent, err := parentOf(e.Sites(), folder)
	if err != nil {
		return nil, err
	}
	list, err := gitops.Branches(parent.Path)
	if err != nil {
		return nil, err
	}
	has := map[string]string{} // branch -> worktree id
	for _, w := range readWorktrees(parent.Path, false) {
		has[w.Branch] = parent.Folder + "@" + w.Name
	}
	local := map[string]bool{}
	for _, b := range list {
		if !b.Remote {
			local[b.Name] = true
		}
	}
	cur := gitops.CurrentBranch(parent.Path)
	out := []WorktreeBranch{}
	for _, b := range list {
		wb := WorktreeBranch{Name: b.Name, Ref: b.Name, Remote: b.Remote, Subject: b.Subject, When: b.When}
		if b.Remote {
			_, wb.Name, _ = strings.Cut(b.Name, "/")
			wb.HasLocal = local[wb.Name]
		}
		wb.Current = !b.Remote && b.Name == cur
		wb.Worktree = has[wb.Name]
		out = append(out, wb)
	}
	return map[string]any{"current": cur, "branches": out}, nil
}
