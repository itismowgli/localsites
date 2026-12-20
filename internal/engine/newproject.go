package engine

/*
New project: make a project from nothing, from a git repository or from a folder that already exists.
API registration lives elsewhere; these are the shapes (all JSON, snake_case).

  GitProbe(url string) (ProbeResult, error)
    -> {"ok":bool, "default_branch":"main", "branches":["main","dev"], "needs_auth":bool, "error":"plain English"}
    An error is returned only when the URL itself is refused (not https, ssh git@host:path or ssh://, a local
    path, file://, a leading "-", or a password inside the URL). A repository that can't be reached comes back
    as ok=false with "error" set; needs_auth=true means "sign in / set up an SSH key".

  NewProject(NewProjectRequest) (jobID string, err error)
    request: {"source":"empty|git|folder", "kind":"laravel|wordpress|nextjs|php|static" (empty source),
              "git_url":"", "branch":"" (default branch), "folder_path":"/abs/path" (folder source),
              "name":"my-app" (folder name; git: defaults to the repository name), "root_index":0 (projects folder),
              "php":"8.4" (optional), "database":true, "wp_admin":{"user":"admin","email":"me@x.test"}}
    WordPress always gets a database. The WordPress admin password is generated and kept in the keychain
    (WPAdminPassword(folder)); it is never logged or put in a command line.
    Everything that can be refused (bad name, folder not empty, unknown PHP...) is refused here, before
    the job starts. Output is appended to the project's install log (Log("site-install", folder)).

  NewProjectStatus(jobID string) (Job, error)
    -> {"id","folder","url","state":"running|done|failed",
        "steps":[{"id","label","state":"pending|running|done|failed|skipped","detail","log"}], "log_tail"}
    A failed "migrate" or "wpinstall" step is soft: the job still ends "done". Any other failed step ends the
    job as "failed".

  NewProjectRetry(jobID, step string) error
    Re-runs a failed step, then carries on with the steps after it.
*/

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // wordpress.org publishes a SHA-1 for its download
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"io"
	"math/big"
	"net/http"
	"net/mail"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/localsites/localsites/internal/config"
	"github.com/localsites/localsites/internal/runtime"
	"github.com/localsites/localsites/internal/secrets"
)

/* ------------------------------------------------------------------ git probe */

// ProbeResult is what GitProbe learned about a repository.
type ProbeResult struct {
	OK            bool     `json:"ok"`
	DefaultBranch string   `json:"default_branch,omitempty"`
	Branches      []string `json:"branches"`
	NeedsAuth     bool     `json:"needs_auth"`
	Error         string   `json:"error,omitempty"`
}

var (
	scpURLRe     = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*@[A-Za-z0-9][A-Za-z0-9.-]*:[^\s-][^\s]*$`)
	gitBranchRe  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._/@+-]{0,199}$`)
	gitProbeWait = 20 * time.Second
)

// localGitAllowed is the test hook: with LOCALSITES_HOME set (a sandbox), a repository folder inside that
// home may be used, so tests can clone from a bare repository on disk. It is never true for a real user.
func localGitAllowed(path string) bool {
	home := os.Getenv("LOCALSITES_HOME")
	if home == "" || !filepath.IsAbs(path) {
		return false
	}
	st, err := os.Stat(path)
	if err != nil || !st.IsDir() {
		return false
	}
	rel, err := filepath.Rel(filepath.Clean(home), filepath.Clean(path))
	return err == nil && rel != "." && !strings.HasPrefix(rel, "..")
}

// validateGitURL accepts https://host/path, ssh://[user@]host/path and git@host:path. Local paths, file://,
// http://, anything starting with "-" and URLs that carry a password are refused.
func validateGitURL(raw string) error {
	u := strings.TrimSpace(raw)
	switch {
	case u == "":
		return errors.New("enter the repository address")
	case strings.HasPrefix(u, "-"):
		return errors.New("that doesn't look like a repository address")
	case len(u) > 500 || strings.ContainsAny(u, " \t\r\n\x00\\") || strings.ContainsFunc(u, func(r rune) bool { return r < 0x20 || r == 0x7f }):
		return errors.New("that doesn't look like a repository address")
	case localGitAllowed(u):
		return nil
	case strings.HasPrefix(strings.ToLower(u), "file:"):
		return errors.New("local repositories aren't supported; use an https or ssh address")
	}
	if scpURLRe.MatchString(u) {
		return nil
	}
	p, err := url.Parse(u)
	if err != nil || p.Host == "" || p.Hostname() == "" || strings.HasPrefix(p.Hostname(), "-") {
		return errors.New("use an https address (https://github.com/you/repo.git) or an ssh address (git@github.com:you/repo.git)")
	}
	switch strings.ToLower(p.Scheme) {
	case "https", "ssh":
	default:
		return errors.New("use an https address (https://github.com/you/repo.git) or an ssh address (git@github.com:you/repo.git)")
	}
	if p.User != nil {
		if _, hasPw := p.User.Password(); hasPw || strings.ToLower(p.Scheme) == "https" {
			return errors.New("don't put a password or token in the address; sign in with an SSH key or a git credential helper instead")
		}
	}
	return nil
}

// gitEnv is the environment for git commands that must never wait for a person.
func gitEnv() []string {
	env := []string{"GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never", "LC_ALL=C"}
	if os.Getenv("GIT_SSH_COMMAND") == "" {
		env = append(env, "GIT_SSH_COMMAND=ssh -o BatchMode=yes -o StrictHostKeyChecking=accept-new -o ConnectTimeout=15")
	}
	return env
}

// gitProtocolArgs keeps git from using transports that can run commands or read local files.
func gitProtocolArgs(rawURL string) []string {
	args := []string{"-c", "protocol.ext.allow=never"}
	if !localGitAllowed(strings.TrimSpace(rawURL)) {
		args = append(args, "-c", "protocol.file.allow=never")
	}
	return args
}

// GitProbe asks the remote which branches exist and which one is the default. It never prompts.
func (e *Engine) GitProbe(rawURL string) (ProbeResult, error) {
	rawURL = strings.TrimSpace(rawURL)
	if err := validateGitURL(rawURL); err != nil {
		return ProbeResult{Branches: []string{}}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitProbeWait)
	defer cancel()
	args := append(gitProtocolArgs(rawURL), "ls-remote", "--symref", "--", rawURL)
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Env = append(os.Environ(), gitEnv()...)
	var out, errb limitedBuffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if ctx.Err() != nil {
		return ProbeResult{Branches: []string{}, Error: "The server took too long to answer. Check the address and your connection."}, nil
	}
	if err != nil {
		res := classifyGitError(errb.String())
		if _, lerr := exec.LookPath("git"); lerr != nil {
			res.Error = "git isn't installed. Install it first (for example with Homebrew: brew install git)."
		}
		return res, nil
	}
	res := parseLsRemote(out.String())
	if res.DefaultBranch == "" && len(res.Branches) == 0 {
		res.Error = "That repository is empty: it has no branches yet."
		return res, nil
	}
	res.OK = true
	return res, nil
}

// parseLsRemote reads `git ls-remote --symref` output.
func parseLsRemote(out string) ProbeResult {
	res := ProbeResult{Branches: []string{}}
	for _, line := range strings.Split(out, "\n") {
		if rest, ok := strings.CutPrefix(line, "ref: refs/heads/"); ok {
			if name, tgt, ok := strings.Cut(rest, "\t"); ok && strings.TrimSpace(tgt) == "HEAD" {
				res.DefaultBranch = name
			}
			continue
		}
		_, ref, ok := strings.Cut(line, "\t")
		if ok && strings.HasPrefix(ref, "refs/heads/") && len(res.Branches) < 500 {
			res.Branches = append(res.Branches, strings.TrimPrefix(ref, "refs/heads/"))
		}
	}
	sort.Strings(res.Branches)
	if res.DefaultBranch == "" && len(res.Branches) > 0 { // no symref (old servers): prefer the usual names
		res.DefaultBranch = res.Branches[0]
		for _, c := range []string{"main", "master"} {
			if sliceHas(res.Branches, c) {
				res.DefaultBranch = c
				break
			}
		}
	}
	return res
}

func sliceHas(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// classifyGitError turns git's stderr into a sentence a person can act on.
func classifyGitError(stderr string) ProbeResult {
	low := strings.ToLower(stderr)
	res := ProbeResult{Branches: []string{}}
	has := func(s ...string) bool {
		for _, x := range s {
			if strings.Contains(low, x) {
				return true
			}
		}
		return false
	}
	switch {
	case has("could not read username", "could not read password", "terminal prompts disabled", "authentication failed",
		"permission denied", "publickey", "access denied", "http basic", "returned error: 401", "returned error: 403", "host key verification failed"):
		res.NeedsAuth = true
		res.Error = "This repository is private, or you aren't signed in. Use an SSH address with a key added to your Git account, or set up a git credential helper, then try again."
	case has("repository not found", "not found", "does not appear to be a git repository", "returned error: 404"):
		res.Error = "No repository was found at that address. Check the spelling (and that you can see it on the website)."
	case has("could not resolve host", "unable to access", "connection refused", "timed out", "network is unreachable", "connection reset", "could not connect", "no route to host"):
		res.Error = "Couldn't reach the server. Check your internet connection and the address."
	default:
		res.Error = "Couldn't read that repository. " + npLastLine(stderr)
	}
	return res
}

// limitedBuffer keeps at most 64 KB of the start of what is written to it.
type limitedBuffer struct{ b []byte }

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if room := 64<<10 - len(l.b); room > 0 {
		l.b = append(l.b, p[:min(room, len(p))]...)
	}
	return len(p), nil
}
func (l *limitedBuffer) String() string { return string(l.b) }

func npLastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if t := strings.TrimSpace(lines[i]); t != "" {
			if len(t) > 300 {
				t = t[:300]
			}
			return t
		}
	}
	return ""
}

/* ------------------------------------------------------------------ requests and jobs */

type WPAdmin struct {
	User  string `json:"user"`
	Email string `json:"email"`
}

type NewProjectRequest struct {
	Source     string   `json:"source"` // empty | git | folder
	Kind       string   `json:"kind,omitempty"`
	GitURL     string   `json:"git_url,omitempty"`
	Branch     string   `json:"branch,omitempty"`
	FolderPath string   `json:"folder_path,omitempty"`
	Name       string   `json:"name,omitempty"`
	RootIndex  int      `json:"root_index"`
	PHP        string   `json:"php,omitempty"`
	Database   bool     `json:"database"`
	WPAdmin    *WPAdmin `json:"wp_admin,omitempty"`
}

type JobStep struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	State  string `json:"state"` // pending | running | done | failed | skipped
	Detail string `json:"detail,omitempty"`
	Log    string `json:"log,omitempty"`
}

type Job struct {
	ID      string    `json:"id"`
	Folder  string    `json:"folder"`
	URL     string    `json:"url,omitempty"`
	State   string    `json:"state"` // running | done | failed
	Steps   []JobStep `json:"steps"`
	LogTail string    `json:"log_tail"`
}

type npStep struct {
	JobStep
	soft bool
	run  func(*npJob) (detail string, skipped bool, err error)
}

type npJob struct {
	e       *Engine
	id      string
	req     NewProjectRequest
	root    config.Root
	path    string // the project's folder
	name    string
	logFile string
	created time.Time

	mu       sync.Mutex
	folder   string
	url      string
	domain   string
	state    string
	steps    []*npStep
	tail     []byte
	stepOut  []byte
	dbName   string
	creds    *Credentials // kept in memory only
	fresh    bool         // the project folder was made by this job (so a failed first step may clear it)
	finished time.Time
}

var newProjectJobs = struct {
	sync.Mutex
	m map[string]*npJob
}{m: map[string]*npJob{}}

const stepSlowTimeout = 30 * time.Minute

var wpSoftSteps = map[string]bool{"migrate": true, "wpinstall": true}

func randID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func repoName(rawURL string) string {
	s := strings.TrimRight(strings.TrimSpace(rawURL), "/")
	s = strings.TrimSuffix(s, ".git")
	if i := strings.LastIndexAny(s, "/:"); i >= 0 {
		s = s[i+1:]
	}
	return s
}

func projectRoots(cfg config.Config) []config.Root {
	if len(cfg.Settings.Roots) > 0 {
		return cfg.Settings.Roots
	}
	return []config.Root{{Path: cfg.Settings.SitesRoot, Label: "localhost"}}
}

var nextNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

// NewProject validates the request and starts building the project in the background.
func (e *Engine) NewProject(req NewProjectRequest) (string, error) {
	req.Name = strings.TrimSpace(req.Name)
	req.GitURL, req.Branch = strings.TrimSpace(req.GitURL), strings.TrimSpace(req.Branch)
	cfg := e.Store.Get()
	roots := projectRoots(cfg)
	if req.PHP != "" {
		if _, ok := runtime.FindPHP(req.PHP); !ok {
			return "", errors.New("PHP " + req.PHP + " is not installed")
		}
	}
	j := &npJob{e: e, id: randID(), req: req, state: "running", created: time.Now()}
	switch req.Source {
	case "empty":
		switch req.Kind {
		case "laravel", "wordpress", "nextjs", "php", "static":
		default:
			return "", errors.New("choose what to start with: Laravel, WordPress, Next.js, PHP or a plain website")
		}
		if req.Kind == "nextjs" && !nextNameRe.MatchString(req.Name) {
			return "", errors.New("for a Next.js project use lowercase letters, digits, dashes and dots in the name")
		}
		if req.Kind == "wordpress" {
			j.req.Database = true
			if a := req.WPAdmin; a != nil {
				if !regexp.MustCompile(`^[A-Za-z0-9_.-]{1,60}$`).MatchString(a.User) {
					return "", errors.New("the admin username may use letters, digits, dots, dashes and underscores")
				}
				if _, err := mail.ParseAddress(a.Email); err != nil || strings.ContainsAny(a.Email, " <>\"") {
					return "", errors.New("enter a valid admin email address")
				}
			}
		}
	case "git":
		if err := validateGitURL(req.GitURL); err != nil {
			return "", err
		}
		if req.Branch != "" && (!gitBranchRe.MatchString(req.Branch) || strings.Contains(req.Branch, "..")) {
			return "", errors.New("that branch name isn't valid")
		}
		if req.Name == "" {
			j.req.Name = repoName(req.GitURL)
		}
	case "folder":
		p := filepath.Clean(req.FolderPath)
		if !filepath.IsAbs(p) || !isDir(p) {
			return "", errors.New("choose an existing folder")
		}
		if filepath.Dir(p) == p || filepath.Dir(p) == string(filepath.Separator) {
			return "", errors.New("choose a project folder, not a whole drive")
		}
		j.path, j.name = p, filepath.Base(p)
	default:
		return "", errors.New("source must be empty, git or folder")
	}

	if req.Source != "folder" {
		if req.RootIndex < 0 || req.RootIndex >= len(roots) {
			return "", errors.New("choose one of your projects folders")
		}
		j.root = roots[req.RootIndex]
		if j.root.Layout == "groups" {
			return "", errors.New("that projects folder only holds groups of projects; choose another")
		}
		if !isDir(j.root.Path) {
			return "", errors.New("the projects folder " + j.root.Path + " doesn't exist")
		}
		j.name = j.req.Name
		if !validFolderName.MatchString(j.name) || skipDirs[j.name] || strings.HasSuffix(j.name, ".") {
			return "", errors.New("use letters, digits, spaces, dots, dashes and underscores for the name (no slashes)")
		}
		j.path = filepath.Join(j.root.Path, j.name)
		if ents, err := os.ReadDir(j.path); err == nil && len(ents) > 0 {
			return "", fmt.Errorf("the folder %s already exists and isn't empty", j.path)
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("can't use %s: %v", j.path, err)
		}
		j.folder = j.name
		if req.RootIndex > 0 {
			j.folder = j.root.Label + "/" + j.name
		}
	}
	newProjectJobs.Lock()
	for id, o := range newProjectJobs.m {
		o.mu.Lock()
		if o.path == j.path && o.state == "running" {
			o.mu.Unlock()
			newProjectJobs.Unlock()
			return "", errors.New("this project is already being created")
		}
		if o.state != "running" && time.Since(o.finished) > time.Hour {
			delete(newProjectJobs.m, id)
		}
		o.mu.Unlock()
	}
	newProjectJobs.m[j.id] = j
	newProjectJobs.Unlock()

	j.logFile = filepath.Join(e.P.SiteLogs, fileKey(j.folder)+"-install.log")
	_ = os.MkdirAll(e.P.SiteLogs, 0o755)
	if j.folder != "" {
		_ = os.Remove(j.logFile)
	}
	j.steps = j.plan()
	go j.runFrom(0)
	return j.id, nil
}

func (e *Engine) npJob(id string) (*npJob, error) {
	newProjectJobs.Lock()
	defer newProjectJobs.Unlock()
	j, ok := newProjectJobs.m[id]
	if !ok {
		return nil, errors.New("unknown job")
	}
	return j, nil
}

// NewProjectStatus reports a job's progress.
func (e *Engine) NewProjectStatus(id string) (Job, error) {
	j, err := e.npJob(id)
	if err != nil {
		return Job{}, err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	out := Job{ID: j.id, Folder: j.folder, URL: j.url, State: j.state, Steps: []JobStep{}, LogTail: string(j.tail)}
	for _, s := range j.steps {
		out.Steps = append(out.Steps, s.JobStep)
	}
	return out, nil
}

// NewProjectRetry runs a failed step again and carries on with the rest.
func (e *Engine) NewProjectRetry(id, step string) error {
	j, err := e.npJob(id)
	if err != nil {
		return err
	}
	j.mu.Lock()
	if j.state == "running" {
		j.mu.Unlock()
		return errors.New("this project is still being created")
	}
	idx := -1
	for i, s := range j.steps {
		if s.ID == step {
			idx = i
		}
	}
	if idx < 0 || j.steps[idx].State != "failed" {
		j.mu.Unlock()
		return errors.New("that step didn't fail")
	}
	j.steps[idx].State, j.steps[idx].Detail, j.steps[idx].Log = "pending", "", ""
	j.state = "running"
	j.mu.Unlock()
	go j.runFrom(idx)
	return nil
}

// WPAdminPassword returns the WordPress admin password generated for a project (kept in the keychain).
func (e *Engine) WPAdminPassword(folder string) (string, error) {
	pw, err := e.Secrets.Get("wp-admin-" + config.Slug(folder))
	if errors.Is(err, secrets.ErrNotFound) {
		return "", errors.New("no WordPress admin password was saved for this project")
	}
	if err != nil {
		return "", err
	}
	return pw, nil
}

/* ------------------------------------------------------------------ running */

func (j *npJob) step(id, label string, run func(*npJob) (string, bool, error)) *npStep {
	return &npStep{JobStep: JobStep{ID: id, Label: label, State: "pending"}, soft: wpSoftSteps[id], run: run}
}

func (j *npJob) plan() []*npStep {
	r := j.req
	db := j.step("database", "Create the database", (*npJob).stepDatabase)
	settings := j.step("settings", "Save the site settings", (*npJob).stepSettings)
	enable := j.step("enable", "Switch the site on", (*npJob).stepEnable)
	env := j.step("env", "Fill in .env", (*npJob).stepEnv)
	key := j.step("key", "Generate the app key", (*npJob).stepKey)
	migrate := j.step("migrate", "Set up the database tables", (*npJob).stepMigrate)
	switch r.Source {
	case "git":
		return []*npStep{j.step("files", "Download the code", (*npJob).stepClone), j.step("deps", "Install dependencies", (*npJob).stepDeps),
			db, env, key, migrate, settings, enable}
	case "folder":
		return []*npStep{j.step("files", "Add the folder", (*npJob).stepRegister), db, settings, enable}
	}
	switch r.Kind {
	case "laravel":
		return []*npStep{j.step("files", "Create the Laravel project", (*npJob).stepLaravel), db, env, key, migrate, settings, enable}
	case "wordpress":
		return []*npStep{j.step("files", "Download WordPress", (*npJob).stepWordPress), db,
			j.step("wpconfig", "Write wp-config.php", (*npJob).stepWPConfig),
			j.step("wpinstall", "Install WordPress", (*npJob).stepWPInstall), settings, enable}
	case "nextjs":
		return []*npStep{j.step("files", "Create the Next.js project", (*npJob).stepNext), db, settings, enable}
	}
	return []*npStep{j.step("files", "Create the files", (*npJob).stepStarter), db, settings, enable}
}

func (j *npJob) runFrom(from int) {
	defer func() {
		if r := recover(); r != nil {
			j.mu.Lock()
			j.state, j.finished = "failed", time.Now()
			for _, s := range j.steps {
				if s.State == "running" {
					s.State, s.Detail = "failed", fmt.Sprint("unexpected error: ", r)
				}
			}
			j.mu.Unlock()
			j.e.Changes.Bump()
		}
	}()
	for i := from; i < len(j.steps); i++ {
		s := j.steps[i]
		j.mu.Lock()
		if s.State == "done" || s.State == "skipped" {
			j.mu.Unlock()
			continue
		}
		s.State, j.stepOut = "running", nil
		j.mu.Unlock()
		j.e.Changes.Bump()

		detail, skipped, err := s.run(j)

		j.mu.Lock()
		s.Log = npLastLines(string(j.stepOut), 12)
		switch {
		case err != nil:
			s.State, s.Detail = "failed", err.Error()
		case skipped:
			s.State, s.Detail = "skipped", detail
		default:
			s.State, s.Detail = "done", detail
		}
		hard := err != nil && !s.soft
		if hard {
			j.state, j.finished = "failed", time.Now()
		}
		j.mu.Unlock()
		j.e.Changes.Bump()
		if hard {
			return
		}
	}
	j.mu.Lock()
	j.state, j.finished = "done", time.Now()
	j.mu.Unlock()
	j.e.Changes.Bump()
}

func npLastLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// write adds output to the install log, the job's tail and the current step's excerpt.
func (j *npJob) write(p []byte) {
	j.mu.Lock()
	j.tail = append(j.tail, p...)
	if len(j.tail) > 16<<10 {
		j.tail = append([]byte(nil), j.tail[len(j.tail)-16<<10:]...)
	}
	j.stepOut = append(j.stepOut, p...)
	if len(j.stepOut) > 16<<10 {
		j.stepOut = append([]byte(nil), j.stepOut[len(j.stepOut)-16<<10:]...)
	}
	file := j.logFile
	j.mu.Unlock()
	if file != "" {
		if f, err := os.OpenFile(file, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
			_, _ = f.Write(p)
			f.Close()
		}
	}
}

type npWriter struct{ j *npJob }

func (w npWriter) Write(p []byte) (int, error) { w.j.write(p); return len(p), nil }

func (j *npJob) logf(format string, a ...any) { j.write([]byte(fmt.Sprintf(format, a...) + "\n")) }

// run runs a program (never through a shell) and sends its output to the log. The error carries the
// last line of output, which usually says what went wrong.
func (j *npJob) run(dir string, env []string, name string, args ...string) error {
	j.logf("$ %s %s", filepath.Base(name), strings.Join(args, " "))
	ctx, cancel := context.WithTimeout(context.Background(), stepSlowTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	var tail limitedTail
	w := io.MultiWriter(npWriter{j}, &tail)
	cmd.Stdout, cmd.Stderr = w, w
	if err := cmd.Run(); err != nil {
		msg := npLastLine(tail.String())
		if ctx.Err() != nil {
			msg = "it took too long and was stopped"
		}
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("%s failed: %s", filepath.Base(name), msg)
	}
	return nil
}

type limitedTail struct{ b []byte }

func (l *limitedTail) Write(p []byte) (int, error) {
	l.b = append(l.b, p...)
	if len(l.b) > 4096 {
		l.b = l.b[len(l.b)-4096:]
	}
	return len(p), nil
}
func (l *limitedTail) String() string { return string(l.b) }

/* ------------------------------------------------------------------ helpers shared by steps */

// view finds the project in the project list (by its folder) and remembers its id.
func (j *npJob) view() (SiteView, error) {
	for _, s := range j.e.Sites() {
		if s.Path == j.path || realPath(s.Path) == realPath(j.path) {
			j.mu.Lock()
			j.folder, j.domain = s.Folder, s.Domain
			if j.logFile == "" {
				j.logFile = filepath.Join(j.e.P.SiteLogs, fileKey(s.Folder)+"-install.log")
			}
			j.mu.Unlock()
			return s, nil
		}
	}
	return SiteView{}, errors.New("the folder was made, but LocalSites doesn't list it as a project; check the projects folder's layout in Settings")
}

func (j *npJob) toolPath() string { return j.e.devPath(SiteView{}) }

// phpFor is the PHP program for running Composer, artisan and WP-CLI: the project's version once it's known.
func (j *npJob) phpBin() string {
	ver := j.req.PHP
	if ver == "" {
		if s, err := j.view(); err == nil {
			ver = s.PHP
		}
	}
	if ver == "" {
		ver = j.e.Store.Get().Settings.DefaultPHP
	}
	if v, ok := runtime.FindPHP(ver); ok {
		return v.CLI
	}
	if vs := runtime.PHPVersions(); len(vs) > 0 {
		return vs[len(vs)-1].CLI
	}
	return "php"
}

func (j *npJob) composer(dir string, args ...string) error {
	bin, err := lookIn("composer", j.toolPath())
	if err != nil {
		return errors.New("Composer is not installed (brew install composer)")
	}
	return j.run(dir, []string{"PATH=" + j.toolPath(), "COMPOSER_NO_INTERACTION=1", "COMPOSER_ALLOW_SUPERUSER=1", "FORCE_COLOR=0"},
		j.phpBin(), append([]string{bin}, args...)...)
}

func (j *npJob) php(dir string, args ...string) error {
	return j.run(dir, []string{"PATH=" + j.toolPath(), "FORCE_COLOR=0"}, j.phpBin(), args...)
}

// begin checks the folder is still free and notes that this job made it.
func (j *npJob) begin() error {
	ents, err := os.ReadDir(j.path)
	if err == nil && len(ents) > 0 {
		return fmt.Errorf("the folder %s isn't empty", j.path)
	}
	j.mu.Lock()
	j.fresh = true
	j.mu.Unlock()
	return nil
}

// failClean removes what a failed first step left in the folder it started in (only when this job made it).
func (j *npJob) failClean(err error) error {
	j.mu.Lock()
	fresh := j.fresh
	j.mu.Unlock()
	if err != nil && fresh && j.path != "" && filepath.Dir(j.path) == filepath.Clean(j.root.Path) {
		_ = os.RemoveAll(j.path)
	}
	return err
}

/* ------------------------------------------------------------------ steps: files */

func (j *npJob) stepClone() (string, bool, error) {
	if err := j.begin(); err != nil {
		return "", false, err
	}
	args := append(gitProtocolArgs(j.req.GitURL), "clone")
	if j.req.Branch != "" {
		args = append(args, "--branch", j.req.Branch)
	}
	args = append(args, "--", j.req.GitURL, j.path)
	if err := j.run(j.root.Path, gitEnv(), "git", args...); err != nil {
		msg := err.Error()
		if r := classifyGitError(msg); r.NeedsAuth || strings.Contains(strings.ToLower(msg), "not found") {
			err = errors.New(r.Error)
		}
		return "", false, j.failClean(err)
	}
	if _, err := j.view(); err != nil {
		return "", false, err
	}
	fw := detect(j.path)
	if fw.Kind == KindOther {
		return "Downloaded", false, nil
	}
	return "Downloaded (" + strings.TrimSpace(fw.Kind+" "+fw.Version) + ")", false, nil
}

func (j *npJob) stepRegister() (string, bool, error) {
	if _, err := j.view(); err == nil {
		return "It's already in your projects folders", false, nil
	}
	if !looksLikeProject(j.path) {
		return "", false, errors.New("this folder doesn't look like a website yet (no index.php, index.html, composer.json or package.json)")
	}
	cfg := j.e.Store.Get()
	for _, r := range projectRoots(cfg) {
		if rp, p := realPath(r.Path), realPath(j.path); strings.HasPrefix(p, rp+string(os.PathSeparator)) {
			return "", false, errors.New("this folder is inside " + r.Path + " but too deep to be listed; choose a folder directly inside it")
		}
	}
	parent := filepath.Dir(j.path)
	label := regexp.MustCompile(`[^A-Za-z0-9_-]+`).ReplaceAllString(filepath.Base(parent), "-")
	label = strings.Trim(label, "-_")
	if label == "" || len(label) > 38 {
		label = "projects"
	}
	taken := map[string]bool{}
	for _, r := range projectRoots(cfg) {
		taken[strings.ToLower(r.Label)] = true
	}
	for n, base := 2, label; taken[strings.ToLower(label)]; n++ {
		label = fmt.Sprintf("%s-%d", base, n)
	}
	roots := append(append([]config.Root{}, projectRoots(cfg)...), config.Root{Path: parent, Label: label, Layout: "auto"})
	if _, err := j.e.UpdateSettings(SettingsPatch{Roots: &roots}); err != nil {
		return "", false, err
	}
	if _, err := j.view(); err != nil {
		return "", false, err
	}
	return "Added " + parent + " to your projects folders", false, nil
}

func (j *npJob) stepLaravel() (string, bool, error) {
	if err := j.begin(); err != nil {
		return "", false, err
	}
	if err := j.composer(j.root.Path, "create-project", "laravel/laravel", j.path, "--no-progress"); err != nil {
		return "", false, j.failClean(err)
	}
	if _, err := j.view(); err != nil {
		return "", false, err
	}
	return "Laravel is ready", false, nil
}

func (j *npJob) stepNext() (string, bool, error) {
	if err := j.begin(); err != nil {
		return "", false, err
	}
	npx, err := lookIn("npx", j.toolPath())
	if err != nil {
		return "", false, errors.New("Node.js isn't installed (brew install node)")
	}
	env := []string{"PATH=" + j.toolPath(), "CI=1", "FORCE_COLOR=0", "NEXT_TELEMETRY_DISABLED=1"}
	if err := j.run(j.root.Path, env, npx, "--yes", "create-next-app@latest", j.name, "--ts", "--eslint", "--app", "--use-npm",
		"--import-alias", "@/*", "--yes"); err != nil {
		return "", false, j.failClean(err)
	}
	if _, err := j.view(); err != nil {
		return "", false, err
	}
	return "Next.js is ready (LocalSites picks its port)", false, nil
}

func (j *npJob) stepStarter() (string, bool, error) {
	if err := j.begin(); err != nil {
		return "", false, err
	}
	if err := os.MkdirAll(j.path, 0o755); err != nil {
		return "", false, err
	}
	name := html.EscapeString(j.name)
	file, page := "index.html", "<!doctype html><meta charset=\"utf-8\"><title>"+name+"</title>\n<body style=\"font:16px system-ui;padding:48px\"><h1>"+name+"</h1><p>Your new site is running.</p>\n"
	if j.req.Kind == "php" {
		file, page = "index.php", "<?php\n// Created by LocalSites\n?><!doctype html><meta charset=\"utf-8\"><title>"+name+"</title>\n"+
			"<body style=\"font:16px system-ui;padding:48px\"><h1>"+name+"</h1><p>PHP <?= PHP_VERSION ?> is ready.</p>\n"
	}
	if err := os.WriteFile(filepath.Join(j.path, file), []byte(page), 0o644); err != nil {
		return "", false, j.failClean(err)
	}
	if _, err := j.view(); err != nil {
		return "", false, err
	}
	return "Created " + file, false, nil
}

/* ------------------------------------------------------------------ steps: WordPress */

// wpBaseURL is where WordPress is downloaded from (a variable only so tests can point it at a local server).
var wpBaseURL = "https://wordpress.org"

func (j *npJob) stepWordPress() (string, bool, error) {
	if err := j.begin(); err != nil {
		return "", false, err
	}
	if err := os.MkdirAll(j.path, 0o755); err != nil {
		return "", false, err
	}
	j.logf("Downloading WordPress from %s", wpBaseURL)
	if err := fetchWordPress(&http.Client{Timeout: 10 * time.Minute}, wpBaseURL, j.path); err != nil {
		return "", false, j.failClean(err)
	}
	if _, err := j.view(); err != nil {
		return "", false, err
	}
	return "Downloaded the latest WordPress (checksum verified)", false, nil
}

const (
	maxDownload   = 200 << 20
	maxExtracted  = 800 << 20
	maxArchiveLen = 30000
)

// fetchWordPress downloads latest.tar.gz from base, checks it against the SHA-1 wordpress.org publishes
// next to it, and unpacks it into dest without its top "wordpress/" folder.
func fetchWordPress(c *http.Client, base, dest string) error {
	get := func(path string, limit int64) (io.ReadCloser, error) {
		res, err := c.Get(base + path)
		if err != nil {
			return nil, errors.New("couldn't reach wordpress.org; check your internet connection")
		}
		if res.StatusCode != 200 {
			res.Body.Close()
			return nil, fmt.Errorf("wordpress.org answered %d for %s", res.StatusCode, path)
		}
		return struct {
			io.Reader
			io.Closer
		}{io.LimitReader(res.Body, limit+1), res.Body}, nil
	}
	tmp, err := os.MkdirTemp("", "localsites-wp-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	body, err := get("/latest.tar.gz", maxDownload)
	if err != nil {
		return err
	}
	file := filepath.Join(tmp, "latest.tar.gz")
	f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		body.Close()
		return err
	}
	h := sha1.New() //nolint:gosec
	n, err := io.Copy(io.MultiWriter(f, h), body)
	body.Close()
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return errors.New("the WordPress download was interrupted")
	}
	if n > maxDownload {
		return errors.New("the WordPress download is larger than expected; stopped")
	}
	sb, err := get("/latest.tar.gz.sha1", 1024)
	if err != nil {
		return err
	}
	sumText, _ := io.ReadAll(sb)
	sb.Close()
	fields := strings.Fields(string(sumText))
	if len(fields) == 0 || !strings.EqualFold(fields[0], hex.EncodeToString(h.Sum(nil))) {
		return errors.New("the WordPress download didn't match its published checksum, so it was not used")
	}
	in, err := os.Open(file)
	if err != nil {
		return err
	}
	defer in.Close()
	return extractTarGz(in, dest, 1)
}

// extractTarGz unpacks a .tar.gz into dest, dropping the first `strip` path parts of each entry. It
// refuses absolute names, "..", links of any kind, special files, and anything that would overwrite a file.
func extractTarGz(r io.Reader, dest string, strip int) error {
	zr, err := gzip.NewReader(r)
	if err != nil {
		return errors.New("the download isn't a valid archive")
	}
	defer zr.Close()
	tr := tar.NewReader(zr)
	var total int64
	for count := 0; ; count++ {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return errors.New("the archive is damaged")
		}
		if count > maxArchiveLen {
			return errors.New("the archive has too many files")
		}
		name := strings.ReplaceAll(h.Name, "\\", "/")
		if strings.HasPrefix(name, "/") || strings.ContainsRune(name, 0) {
			return fmt.Errorf("the archive has an unsafe path (%q)", h.Name)
		}
		parts := strings.Split(strings.TrimSuffix(name, "/"), "/")
		for _, p := range parts {
			if p == ".." {
				return fmt.Errorf("the archive has an unsafe path (%q)", h.Name)
			}
		}
		switch h.Typeflag {
		case tar.TypeXGlobalHeader:
			continue
		case tar.TypeSymlink, tar.TypeLink:
			return fmt.Errorf("the archive contains a link (%q), which isn't allowed", h.Name)
		case tar.TypeDir, tar.TypeReg:
		default:
			return fmt.Errorf("the archive contains an unsupported entry (%q)", h.Name)
		}
		if len(parts) <= strip {
			continue
		}
		rel := filepath.FromSlash(strings.Join(parts[strip:], "/"))
		if !filepath.IsLocal(rel) {
			return fmt.Errorf("the archive has an unsafe path (%q)", h.Name)
		}
		target := filepath.Join(dest, rel)
		if h.Typeflag == tar.TypeDir {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if total += h.Size; total > maxExtracted || h.Size < 0 {
			return errors.New("the archive is larger than expected")
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if h.FileInfo().Mode()&0o111 != 0 {
			mode = 0o755
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if err != nil {
			return fmt.Errorf("couldn't write %s: %v", rel, err)
		}
		_, err = io.Copy(out, io.LimitReader(tr, h.Size))
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
	}
}

var wpSaltKeys = []string{"AUTH_KEY", "SECURE_AUTH_KEY", "LOGGED_IN_KEY", "NONCE_KEY", "AUTH_SALT", "SECURE_AUTH_SALT", "LOGGED_IN_SALT", "NONCE_SALT"}

const saltChars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789!@#%^&*()-_=+[]{}<>,.?/|~;:"

// newSalt is 64 random characters from crypto/rand, none of which needs escaping in a PHP string.
func newSalt() string {
	b := make([]byte, 64)
	for i := range b {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(saltChars))))
		if err != nil {
			panic("no randomness: " + err.Error())
		}
		b[i] = saltChars[n.Int64()]
	}
	return string(b)
}

func phpQuote(v string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(v) + "'"
}

// buildWPConfig fills wp-config-sample.php with the database login and fresh salts.
func buildWPConfig(sample []byte, host, name, user, pass string, salt func() string) ([]byte, error) {
	out := string(sample)
	set := func(key, val string) error {
		re := regexp.MustCompile(`(?m)^(\s*define\(\s*'` + key + `'\s*,\s*)'[^']*'(\s*\);)`)
		if !re.MatchString(out) {
			return fmt.Errorf("wp-config-sample.php has no %s line", key)
		}
		out = re.ReplaceAllStringFunc(out, func(m string) string {
			g := re.FindStringSubmatch(m)
			return g[1] + phpQuote(val) + g[2]
		})
		return nil
	}
	for k, v := range map[string]string{"DB_NAME": name, "DB_USER": user, "DB_PASSWORD": pass, "DB_HOST": host} {
		if err := set(k, v); err != nil {
			return nil, err
		}
	}
	for _, k := range wpSaltKeys {
		if err := set(k, salt()); err != nil {
			return nil, err
		}
	}
	return []byte(out), nil
}

func (j *npJob) stepWPConfig() (string, bool, error) {
	dest := filepath.Join(j.path, "wp-config.php")
	if exists(dest) {
		return "wp-config.php is already there", true, nil
	}
	if j.creds == nil {
		return "", false, errors.New("the database wasn't created")
	}
	sample, err := config.ReadProjectFile(filepath.Join(j.path, "wp-config-sample.php"))
	if err != nil {
		return "", false, errors.New("wp-config-sample.php is missing")
	}
	c := j.creds
	out, err := buildWPConfig(sample, fmt.Sprintf("127.0.0.1:%d", c.Port), c.Database, c.User, c.Password, newSalt)
	if err != nil {
		return "", false, err
	}
	if err := os.WriteFile(dest, out, 0o600); err != nil {
		return "", false, err
	}
	return "Wrote wp-config.php with the database login and new security keys", false, nil
}

func (j *npJob) stepWPInstall() (string, bool, error) {
	s, err := j.view()
	if err != nil {
		return "", false, err
	}
	wp, err := lookIn("wp", j.toolPath())
	if err != nil {
		return "WP-CLI isn't installed, so finish the install in your browser once the site is on: https://" + s.Domain, true, nil
	}
	admin := WPAdmin{User: "admin", Email: "admin@" + s.Domain}
	if a := j.req.WPAdmin; a != nil {
		admin = *a
	}
	key := "wp-admin-" + config.Slug(s.Folder)
	pw, gerr := secrets.GetOrCreate(j.e.Secrets, key, func() string { return secrets.Generate(20) })
	if gerr != nil {
		return "", false, errors.New("couldn't read or save the admin password in the keychain")
	}
	dir, err := os.MkdirTemp("", "localsites-wpcli-")
	if err != nil {
		return "", false, err
	}
	defer os.RemoveAll(dir)
	cfgFile := filepath.Join(dir, "wp-cli.yml") // the password goes through a private file, never the command line
	if err := os.WriteFile(cfgFile, []byte("core install:\n  admin_password: \""+pw+"\"\n"), 0o600); err != nil {
		return "", false, err
	}
	env := []string{"PATH=" + j.toolPath(), "WP_CLI_CONFIG_PATH=" + cfgFile, "FORCE_COLOR=0"}
	if err := j.run(j.path, env, j.phpBin(), wp, "core", "install", "--path="+j.path, "--url=https://"+s.Domain, "--title="+j.name,
		"--admin_user="+admin.User, "--admin_email="+admin.Email, "--skip-email"); err != nil {
		return "", false, errors.New(err.Error() + ". You can finish the install in your browser: https://" + s.Domain)
	}
	return "WordPress is installed. Admin user " + admin.User + "; its password is saved in your keychain", false, nil
}

/* ------------------------------------------------------------------ steps: dependencies, database, .env */

func (j *npJob) stepDeps() (string, bool, error) {
	var did []string
	if exists(filepath.Join(j.path, "composer.json")) && !exists(filepath.Join(j.path, "vendor", "autoload.php")) {
		if err := j.composer(j.path, "install", "--no-interaction", "--no-progress"); err != nil {
			return "", false, err
		}
		did = append(did, "Composer")
	}
	if exists(filepath.Join(j.path, "package.json")) && !isDir(filepath.Join(j.path, "node_modules")) {
		pm := packageManager(j.path)
		bin, err := lookIn(pm, j.toolPath())
		if err != nil {
			return "", false, fmt.Errorf("%s is not installed", pm)
		}
		if err := j.run(j.path, []string{"PATH=" + j.toolPath(), "FORCE_COLOR=0"}, bin, "install"); err != nil {
			return "", false, err
		}
		did = append(did, pm)
	}
	if len(did) == 0 {
		return "Nothing to install", true, nil
	}
	return "Installed with " + strings.Join(did, " and "), false, nil
}

var dbNameClean = regexp.MustCompile(`[^a-z0-9]+`)

// dbNameFor makes a database name from a project name that no existing database uses.
func dbNameFor(name string, taken func(string) bool) string {
	base := strings.Trim(dbNameClean.ReplaceAllString(strings.ToLower(name), "_"), "_")
	if base == "" {
		base = "site"
	}
	if len(base) > 40 {
		base = strings.Trim(base[:40], "_")
	}
	out := base
	for n := 2; taken(out); n++ {
		out = fmt.Sprintf("%s_%d", base, n)
	}
	return out
}

func (j *npJob) stepDatabase() (string, bool, error) {
	if !j.req.Database {
		return "No database was asked for", true, nil
	}
	if j.creds != nil {
		return "Database " + j.dbName + " is ready", false, nil
	}
	list, err := j.e.Databases()
	if err != nil {
		return "", false, fmt.Errorf("couldn't reach LocalSites MySQL: %v", err)
	}
	have := map[string]bool{}
	for _, d := range list {
		have[strings.ToLower(d.Name)] = true
	}
	name := dbNameFor(j.name, func(n string) bool { return have[n] })
	c, err := j.e.CreateDatabase(name)
	if err != nil {
		return "", false, err
	}
	j.mu.Lock()
	j.dbName, j.creds = name, &c
	j.mu.Unlock()
	return "Created the database " + name + " with its own login", false, nil
}

type envKV struct{ k, v string }

// fillEnv sets keys in .env text: an existing line is changed in place, a commented-out one (# KEY=...) is
// switched on, and a missing one is added at the end when add is true.
func fillEnv(data []byte, kvs []envKV, add bool) []byte {
	for _, kv := range kvs {
		if out, ok := setEnvValue(data, kv.k, kv.v); ok {
			data = out
			continue
		}
		re := regexp.MustCompile(`(?m)^[ \t]*#[ \t]*` + regexp.QuoteMeta(kv.k) + `[ \t]*=.*$`)
		if loc := re.FindIndex(data); loc != nil {
			data = append(append(append([]byte{}, data[:loc[0]]...), []byte(kv.k+"="+kv.v)...), data[loc[1]:]...)
			continue
		}
		if add {
			if len(data) > 0 && data[len(data)-1] != '\n' {
				data = append(data, '\n')
			}
			data = append(data, []byte(kv.k+"="+kv.v+"\n")...)
		}
	}
	return data
}

func hasEnvKey(data []byte, key string) bool {
	return regexp.MustCompile(`(?m)^[ \t]*#?[ \t]*(export[ \t]+)?` + regexp.QuoteMeta(key) + `[ \t]*=`).Match(data)
}

// envDBValues are the database lines for a project's .env, in the style the project already uses.
func envDBValues(data []byte, c Credentials) []envKV {
	if hasEnvKey(data, "DB_NAME") && !hasEnvKey(data, "DB_DATABASE") && !hasEnvKey(data, "DB_CONNECTION") {
		return []envKV{{"DB_NAME", c.Database}, {"DB_USER", c.User}, {"DB_PASS", c.Password}, {"DB_HOST", "localhost"}}
	}
	return []envKV{{"DB_CONNECTION", "mysql"}, {"DB_HOST", "127.0.0.1"}, {"DB_PORT", fmt.Sprint(c.Port)},
		{"DB_DATABASE", c.Database}, {"DB_USERNAME", c.User}, {"DB_PASSWORD", c.Password}}
}

func (j *npJob) stepEnv() (string, bool, error) {
	envFile, example := filepath.Join(j.path, ".env"), filepath.Join(j.path, ".env.example")
	copied := false
	if !exists(envFile) {
		if !exists(example) {
			return "This project has no .env.example", true, nil
		}
		b, err := config.ReadProjectFile(example)
		if err != nil {
			return "", false, err
		}
		if err := writeFileAtomic(envFile, b); err != nil {
			return "", false, err
		}
		copied = true
	}
	s, err := j.view()
	if err != nil {
		return "", false, err
	}
	data, err := config.ReadProjectFile(envFile)
	if err != nil {
		return "", false, err
	}
	data = fillEnv(data, []envKV{{"APP_URL", "https://" + s.Domain}}, false)
	if j.creds != nil {
		data = fillEnv(data, envDBValues(data, *j.creds), true)
	}
	if err := writeFileAtomic(envFile, data); err != nil {
		return "", false, err
	}
	what := "Updated .env"
	if copied {
		what = "Made .env from .env.example"
	}
	if j.creds != nil {
		what += " with the database login and address"
	} else {
		what += " with the site address"
	}
	return what, false, nil
}

func (j *npJob) stepKey() (string, bool, error) {
	if !exists(filepath.Join(j.path, "artisan")) {
		return "Not a Laravel project", true, nil
	}
	_, vals, err := readEnv(filepath.Join(j.path, ".env"))
	if err != nil {
		return "There's no .env yet", true, nil
	}
	if vals["APP_KEY"] != "" {
		return "The app key is already set", true, nil
	}
	if err := j.php(j.path, "artisan", "key:generate", "--force", "--no-interaction"); err != nil {
		return "", false, err
	}
	return "Generated the app key", false, nil
}

func (j *npJob) stepMigrate() (string, bool, error) {
	switch {
	case !exists(filepath.Join(j.path, "artisan")):
		return "Not a Laravel project", true, nil
	case j.creds == nil:
		return "No database was asked for", true, nil
	case !isDir(filepath.Join(j.path, "vendor")):
		return "", false, errors.New("the dependencies aren't installed (no vendor folder)")
	}
	if err := j.php(j.path, "artisan", "migrate", "--force", "--no-interaction"); err != nil {
		return "", false, errors.New(err.Error() + ". The project is set up; run it again after fixing this.")
	}
	return "Created the database tables", false, nil
}

/* ------------------------------------------------------------------ steps: settings, switching on */

func (j *npJob) stepSettings() (string, bool, error) {
	s, err := j.view()
	if err != nil {
		return "", false, err
	}
	patch := SitePatch{}
	if j.req.PHP != "" {
		patch.PHP = &j.req.PHP
	}
	if detect(j.path).Kind == KindLaravel {
		d := "public"
		patch.Docroot = &d
	}
	if j.dbName != "" {
		srv := config.DBLocalSites
		patch.DBServer, patch.Database = &srv, &j.dbName
	}
	if err := j.e.UpdateSite(s.Folder, patch); err != nil {
		return "", false, err
	}
	j.mu.Lock()
	j.url = "https://" + s.Domain
	j.mu.Unlock()
	return "Saved " + s.Domain, false, nil
}

func (j *npJob) stepEnable() (string, bool, error) {
	s, err := j.view()
	if err != nil {
		return "", false, err
	}
	on := true
	if err := j.e.UpdateSite(s.Folder, SitePatch{Enabled: &on}); err != nil {
		return "", false, err
	}
	for _, line := range j.e.Apply() {
		j.logf("%s", line)
	}
	j.e.SiteReady(s.Folder)
	return "Running at https://" + s.Domain, false, nil
}
