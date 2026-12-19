// Package gitops gives each project a safe git panel: status, branches, a commit graph, and
// actions that can't lose work (fetch, fast-forward-only pull, switch/create branch on a clean tree).
//
// git never prompts: credentials come from the user's existing setup (SSH agent, keychain helper);
// anything needing input fails fast with a clear message instead of hanging.
package gitops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// File is one changed file.
type File struct {
	Path   string `json:"path"`
	Status string `json:"status"` // modified | added | deleted | renamed | untracked | conflict
	Staged bool   `json:"staged"`
	Code   string `json:"code"` // M | A | D | R | ?? | U
}

// Status of a repository.
type Status struct {
	Branch    string `json:"branch"`
	Detached  bool   `json:"detached"`
	Upstream  string `json:"upstream,omitempty"`
	Ahead     int    `json:"ahead"`
	Behind    int    `json:"behind"`
	Files     []File `json:"files"`
	Stashes   int    `json:"stashes"`
	Clean     bool   `json:"clean"`
	WebURL    string `json:"web_url,omitempty"` // https page of the repository (GitHub, GitLab, Bitbucket…)
	Fetched   string `json:"last_fetch,omitempty"`
	HasRemote bool   `json:"has_remote"`
}

// Branch is a local or remote branch.
type Branch struct {
	Name     string `json:"name"`
	Remote   bool   `json:"remote"`
	Current  bool   `json:"current"`
	Upstream string `json:"upstream,omitempty"`
	Track    string `json:"track,omitempty"` // "ahead 1, behind 2"
	Subject  string `json:"subject"`
	When     string `json:"when"`
	PR       int    `json:"pull_request,omitempty"` // fetched from this pull request
}

// Commit is one line of the history graph.
type Commit struct {
	Hash    string   `json:"hash,omitempty"`
	Short   string   `json:"short,omitempty"`
	Subject string   `json:"subject,omitempty"`
	Author  string   `json:"author,omitempty"`
	When    string   `json:"when,omitempty"`
	Refs    []string `json:"refs,omitempty"`
	Parents []string `json:"parents"`
	Date    string   `json:"date,omitempty"` // committer date, ISO 8601
	Body    string   `json:"body,omitempty"` // the message after its first line
	Files   int      `json:"files"`          // files changed, lines added and removed (against the first parent)
	Added   int      `json:"added"`
	Removed int      `json:"removed"`
}

var ErrNotRepo = errors.New("not a git repository")

// ErrRejected: a push the remote refused because it has newer commits.
var ErrRejected = errors.New("the remote has newer commits. Pull first")

func run(dir string, timeout time.Duration, args ...string) (string, error) {
	out, _, err := runX(dir, timeout, args...)
	return out, err
}

// runX is run with stdout and stderr kept apart; a failure still carries what git said on both.
// Policy: explicit user actions run git as in the user's own terminal (their config may name programs);
// background work with no user action (AutoFetch) must skip repos where RunsLocalPrograms says so.
func runX(dir string, timeout time.Duration, args ...string) (string, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	// A project's own .git/config and hooks can name programs to run (a folder from a zip or a
	// colleague may carry them), so LocalSites' git commands never run hooks, fsmonitor or ext:: remotes.
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir, "-c", "color.ui=false", "-c", "core.quotepath=false",
		"-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", "-c", "protocol.ext.allow=never", "-c", "diff.external="}, args...)...)
	// GIT_OPTIONAL_LOCKS=0: git status must not lock the index, or a commit in the person's terminal can fail
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=/usr/bin/false", "SSH_ASKPASS=/usr/bin/false",
		"GIT_SSH_COMMAND=ssh -o BatchMode=yes -o ConnectTimeout=10", "LC_ALL=C")
	cmd.Stdin = nil
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return "", "", errors.New("git took too long (network or a credential prompt?)")
	}
	if err != nil {
		msg := strings.TrimSpace(errb.String())
		if strings.Contains(msg, "not a git repository") {
			return "", msg, ErrNotRepo
		}
		if msg == "" {
			msg = err.Error()
		}
		return out.String(), msg, errors.New(friendly(msg))
	}
	return out.String(), errb.String(), nil
}

func friendly(msg string) string {
	lines := strings.Split(msg, "\n")
	last := strings.TrimPrefix(strings.TrimPrefix(lines[len(lines)-1], "fatal: "), "error: ")
	switch {
	case strings.Contains(msg, "Permission denied (publickey)") || strings.Contains(msg, "Host key verification failed"):
		return "the git server refused the SSH key. Check that your SSH agent has the right key for this account"
	case strings.Contains(msg, "could not read Username") || strings.Contains(msg, "Authentication failed"):
		return "the git server needs a login. Sign in once in Terminal (or set up an SSH key) and try again"
	case strings.Contains(msg, "[rejected]") || strings.Contains(msg, "non-fast-forward") || strings.Contains(msg, "fetch first"):
		return ErrRejected.Error()
	case strings.Contains(msg, "Not possible to fast-forward") || strings.Contains(msg, "diverging branches"):
		return "this branch and the remote have both changed. Pull in your editor or terminal to merge or rebase"
	}
	return last
}

// IsRepo reports whether dir is inside a git work tree.
func IsRepo(dir string) bool {
	out, err := run(dir, 5*time.Second, "rev-parse", "--is-inside-work-tree")
	return err == nil && strings.TrimSpace(out) == "true"
}

// GetStatus reads branch, upstream, ahead/behind and changed files.
func GetStatus(dir string) (Status, error) {
	out, err := run(dir, 15*time.Second, "status", "--porcelain=v2", "--branch", "--untracked-files=normal")
	if err != nil {
		return Status{}, err
	}
	st := Status{Files: []File{}}
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "# branch.head "):
			st.Branch = strings.TrimPrefix(line, "# branch.head ")
			st.Detached = st.Branch == "(detached)"
		case strings.HasPrefix(line, "# branch.upstream "):
			st.Upstream = strings.TrimPrefix(line, "# branch.upstream ")
		case strings.HasPrefix(line, "# branch.ab "):
			f := strings.Fields(strings.TrimPrefix(line, "# branch.ab "))
			if len(f) == 2 {
				st.Ahead, _ = strconv.Atoi(strings.TrimPrefix(f[0], "+"))
				b, _ := strconv.Atoi(strings.TrimPrefix(f[1], "-"))
				st.Behind = b
			}
		case strings.HasPrefix(line, "1 ") || strings.HasPrefix(line, "2 "):
			f := strings.SplitN(line, " ", 9)
			if len(f) < 9 {
				continue
			}
			xy, path := f[1], f[8]
			if strings.HasPrefix(line, "2 ") { // rename: "<path>\t<orig>"
				p := strings.SplitN(strings.SplitN(line, " ", 10)[9], "\t", 2)
				path = p[0]
			}
			st.Files = append(st.Files, File{Path: path, Status: statusWord(xy), Staged: xy[0] != '.', Code: statusCode(statusWord(xy))})
		case strings.HasPrefix(line, "u "):
			f := strings.SplitN(line, " ", 11)
			st.Files = append(st.Files, File{Path: f[len(f)-1], Status: "conflict", Code: "U"})
		case strings.HasPrefix(line, "? "):
			st.Files = append(st.Files, File{Path: strings.TrimPrefix(line, "? "), Status: "untracked", Code: "??"})
		}
	}
	st.Clean = len(st.Files) == 0
	st.HasRemote = remoteFor(dir) != ""
	if s, err := run(dir, 5*time.Second, "stash", "list"); err == nil && strings.TrimSpace(s) != "" {
		st.Stashes = len(strings.Split(strings.TrimSpace(s), "\n"))
	}
	if u, err := run(dir, 5*time.Second, "config", "--get", "remote.origin.url"); err == nil {
		st.WebURL = WebURL(strings.TrimSpace(u))
	}
	if g, err := run(dir, 5*time.Second, "rev-parse", "--git-common-dir"); err == nil {
		gd := strings.TrimSpace(g)
		if !filepath.IsAbs(gd) {
			gd = filepath.Join(dir, gd)
		}
		if fi, err := os.Stat(filepath.Join(gd, "FETCH_HEAD")); err == nil {
			st.Fetched = fi.ModTime().Format(time.RFC3339)
		}
	}
	return st, nil
}

func statusCode(word string) string {
	switch word {
	case "added":
		return "A"
	case "deleted":
		return "D"
	case "renamed":
		return "R"
	}
	return "M"
}

func statusWord(xy string) string {
	c := xy[1]
	if c == '.' {
		c = xy[0]
	}
	switch c {
	case 'A':
		return "added"
	case 'D':
		return "deleted"
	case 'R', 'C':
		return "renamed"
	}
	return "modified"
}

var sshHostRe = regexp.MustCompile(`^(?:ssh://)?(?:[^@]+@)?([^:/]+)[:/](.+?)(?:\.git)?/?$`)

// WebURL turns a remote into its web page. SSH aliases ("personal") map to github.com by
// convention unless the alias name says otherwise.
func WebURL(remote string) string {
	if remote == "" {
		return ""
	}
	if strings.HasPrefix(remote, "http") {
		u := regexp.MustCompile(`//[^@/]+@`).ReplaceAllString(remote, "//") // never keep tokens
		return strings.TrimSuffix(strings.TrimSuffix(u, "/"), ".git")
	}
	m := sshHostRe.FindStringSubmatch(remote)
	if m == nil {
		return ""
	}
	host := m[1]
	if !strings.Contains(host, ".") { // SSH config alias, e.g. "personal" → most often GitHub
		host = "github.com"
	}
	return "https://" + host + "/" + m[2]
}

// Branches lists local branches (with tracking info) and remote branches.
func Branches(dir string) ([]Branch, error) {
	out, err := run(dir, 10*time.Second, "for-each-ref", "--sort=-committerdate",
		"--format=%(refname)%09%(HEAD)%09%(upstream:short)%09%(upstream:track,nobracket)%09%(contents:subject)%09%(committerdate:relative)",
		"refs/heads", "refs/remotes")
	if err != nil {
		return nil, err
	}
	prs := PullRequestBranches(dir)
	var list []Branch
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Split(line, "\t")
		if len(f) < 6 {
			continue
		}
		b := Branch{Current: f[1] == "*", Upstream: f[2], Track: f[3], Subject: f[4], When: f[5]}
		if strings.HasPrefix(f[0], "refs/heads/") {
			b.Name = strings.TrimPrefix(f[0], "refs/heads/")
			b.PR = prs[b.Name]
		} else {
			b.Name, b.Remote = strings.TrimPrefix(f[0], "refs/remotes/"), true
			if strings.HasSuffix(b.Name, "/HEAD") {
				continue
			}
		}
		list = append(list, b)
	}
	return list, nil
}

const sep = "\x1f"

// Log returns commits of all branches, newest first, with their parents so the UI can draw the graph.
func Log(dir string, limit int) ([]Commit, error) {
	if limit <= 0 || limit > 500 {
		limit = 80
	}
	// one record per commit (\x1e), fields split by sep; --shortstat adds its line after the body
	out, err := run(dir, 15*time.Second, "log", "--all", "--date-order", fmt.Sprintf("-n%d", limit), "--shortstat",
		"--format=%x1e%H"+sep+"%h"+sep+"%s"+sep+"%an"+sep+"%cr"+sep+"%D"+sep+"%P"+sep+"%cI"+sep+"%b")
	if err != nil {
		if strings.Contains(err.Error(), "does not have any commits") {
			return []Commit{}, nil
		}
		return nil, err
	}
	list := []Commit{}
	for _, rec := range strings.Split(out, "\x1e") {
		f := strings.SplitN(rec, sep, 9)
		if len(f) < 9 {
			continue
		}
		c := Commit{Hash: f[0], Short: f[1], Subject: f[2], Author: f[3], When: f[4], Parents: strings.Fields(f[6]), Date: f[7]}
		for _, r := range strings.Split(f[5], ", ") {
			if r = strings.TrimSpace(strings.TrimPrefix(r, "HEAD -> ")); r != "" && r != "HEAD" {
				c.Refs = append(c.Refs, r)
			}
		}
		body := strings.TrimRight(f[8], "\n ")
		if m := shortstat.FindStringSubmatchIndex(body); m != nil {
			c.Files, _ = strconv.Atoi(body[m[2]:m[3]])
			if m[4] >= 0 {
				c.Added, _ = strconv.Atoi(body[m[4]:m[5]])
			}
			if m[6] >= 0 {
				c.Removed, _ = strconv.Atoi(body[m[6]:m[7]])
			}
			body = body[:m[0]]
		}
		c.Body = strings.TrimSpace(body)
		list = append(list, c)
	}
	return list, nil
}

var shortstat = regexp.MustCompile(`\s*(\d+) files? changed(?:, (\d+) insertions?\(\+\))?(?:, (\d+) deletions?\(-\))?\s*$`)

// Fetch updates remote branches (never changes your files).
func Fetch(dir string) error {
	_, err := run(dir, 90*time.Second, "fetch", "--all", "--prune", "--quiet")
	return err
}

// Pull fast-forwards the current branch. It refuses when there are uncommitted changes or the branch
// has diverged, so nothing can be lost or merged by surprise.
func Pull(dir string) (string, error) {
	st, err := GetStatus(dir)
	if err != nil {
		return "", err
	}
	if !st.Clean {
		return "", fmt.Errorf("%d uncommitted change(s): commit or stash them before pulling", len(st.Files))
	}
	if st.Upstream == "" {
		return "", errors.New("this branch has no upstream branch to pull from")
	}
	if _, err := run(dir, 120*time.Second, "pull", "--ff-only", "--quiet"); err != nil {
		return "", err
	}
	after, _ := GetStatus(dir)
	return fmt.Sprintf("Pulled %d commit(s) into %s", st.Behind, after.Branch), nil
}

var branchRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,120}$`)

// Checkout switches branch on a clean tree. A remote branch ("origin/x") gets a local tracking branch.
func Checkout(dir, name string) error {
	if !branchRe.MatchString(name) || strings.Contains(name, "..") {
		return errors.New("that isn't a valid branch name")
	}
	st, err := GetStatus(dir)
	if err != nil {
		return err
	}
	if !st.Clean {
		return fmt.Errorf("%d uncommitted change(s): commit or stash them before switching branch", len(st.Files))
	}
	if remotes, _ := run(dir, 5*time.Second, "remote"); remotes != "" {
		for _, r := range strings.Fields(remotes) {
			if strings.HasPrefix(name, r+"/") {
				local := strings.TrimPrefix(name, r+"/")
				if _, err := run(dir, 10*time.Second, "rev-parse", "--verify", "--quiet", "refs/heads/"+local); err == nil {
					_, err := run(dir, 30*time.Second, "switch", local)
					return err
				}
				_, err := run(dir, 30*time.Second, "switch", "--track", name)
				return err
			}
		}
	}
	_, err = run(dir, 30*time.Second, "switch", name)
	return err
}

// CreateBranch makes a new branch from the current commit and switches to it (uncommitted changes come along).
func CreateBranch(dir, name string) error {
	if !branchRe.MatchString(name) || strings.Contains(name, "..") || strings.HasSuffix(name, ".lock") {
		return errors.New("that isn't a valid branch name")
	}
	_, err := run(dir, 30*time.Second, "switch", "-c", name)
	return err
}

// ValidBranch checks a branch name with git's own rules (and never accepts "@{-1}" or a leading dash).
func ValidBranch(dir, name string) error {
	if !branchRe.MatchString(name) || strings.Contains(name, "..") || strings.HasSuffix(name, ".lock") {
		return errors.New("that isn't a valid branch name")
	}
	if _, err := run(dir, 5*time.Second, "check-ref-format", "--branch", name); err != nil {
		return errors.New("that isn't a valid branch name")
	}
	return nil
}

// WorktreeAdd checks a branch out into a new folder and returns the branch it checked out. A branch that
// exists is used as it is; a remote ref (origin/feature-x) gets a local branch of the same short name that
// tracks it; a new branch starts at base (the current commit when base is empty).
func WorktreeAdd(dir, path, branch, base string) (string, error) {
	if err := ValidBranch(dir, branch); err != nil {
		return "", err
	}
	if base != "" && (!branchRe.MatchString(base) || strings.Contains(base, "..")) {
		return "", errors.New("that isn't a valid starting point")
	}
	if _, err := run(dir, 10*time.Second, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch); err == nil {
		_, err := run(dir, 2*time.Minute, "worktree", "add", path, branch)
		return branch, err
	}
	if remote, short, ok := strings.Cut(branch, "/"); ok && short != "" && remote != "" {
		if _, err := run(dir, 10*time.Second, "rev-parse", "--verify", "--quiet", "refs/remotes/"+branch); err == nil {
			if _, err := run(dir, 10*time.Second, "rev-parse", "--verify", "--quiet", "refs/heads/"+short); err == nil {
				_, err := run(dir, 2*time.Minute, "worktree", "add", path, short)
				return short, err
			}
			_, err := run(dir, 2*time.Minute, "worktree", "add", "--track", "-b", short, path, branch)
			return short, err
		}
	}
	args := []string{"worktree", "add", "-b", branch, path}
	if base != "" {
		args = append(args, base)
	}
	_, err := run(dir, 2*time.Minute, args...)
	return branch, err
}

// WorktreeRemove deletes a worktree folder. Git refuses when it has changes, unless force is set.
func WorktreeRemove(dir, path string, force bool) error {
	args := []string{"worktree", "remove"}
	if force {
		args = append(args, "--force")
	}
	_, err := run(dir, 2*time.Minute, append(args, path)...)
	return err
}

// WorktreePrune forgets the administrative files of worktrees whose folders are gone.
func WorktreePrune(dir string) error {
	_, err := run(dir, 30*time.Second, "worktree", "prune")
	return err
}

// DeleteBranch deletes a local branch: git branch -d (only when merged), or -D with force.
func DeleteBranch(dir, branch string, force bool) error {
	if err := ValidBranch(dir, branch); err != nil {
		return err
	}
	flag := "-d"
	if force {
		flag = "-D"
	}
	_, err := run(dir, 10*time.Second, "branch", flag, "--", branch)
	return err
}

// CurrentBranch is the branch checked out in dir ("" when HEAD is detached).
func CurrentBranch(dir string) string {
	out, err := run(dir, 5*time.Second, "symbolic-ref", "--short", "-q", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// Changed lists the paths with uncommitted changes (staged, unstaged and untracked).
func Changed(dir string) ([]string, error) {
	out, err := run(dir, 15*time.Second, "status", "--porcelain=v1", "-z", "--untracked-files=normal")
	if err != nil {
		return nil, err
	}
	var files []string
	parts := strings.Split(out, "\x00")
	for i := 0; i < len(parts); i++ {
		e := parts[i]
		if len(e) < 4 {
			continue
		}
		files = append(files, e[3:])
		if e[0] == 'R' || e[0] == 'C' || e[1] == 'R' || e[1] == 'C' {
			i++ // the original name follows
		}
	}
	return files, nil
}

// AheadBehind counts the commits of ref that base lacks (ahead) and the commits of base that ref lacks (behind).
func AheadBehind(dir, base, ref string) (ahead, behind int, err error) {
	out, err := run(dir, 10*time.Second, "rev-list", "--left-right", "--count", base+"..."+ref, "--")
	if err != nil {
		return 0, 0, err
	}
	f := strings.Fields(out)
	if len(f) != 2 {
		return 0, 0, errors.New("unexpected rev-list output")
	}
	behind, _ = strconv.Atoi(f[0])
	ahead, _ = strconv.Atoi(f[1])
	return ahead, behind, nil
}

// Unpushed counts the commits of HEAD that its upstream lacks; -1 when there is no upstream.
func Unpushed(dir string) int {
	out, err := run(dir, 10*time.Second, "rev-list", "--count", "@{upstream}..HEAD", "--")
	if err != nil {
		return -1
	}
	n, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		return -1
	}
	return n
}

// IsAncestor reports whether every commit of ref is already in base.
func IsAncestor(dir, ref, base string) bool {
	_, err := run(dir, 10*time.Second, "merge-base", "--is-ancestor", ref, base)
	return err == nil
}

// LastCommit is the committer date of HEAD, RFC 3339.
func LastCommit(dir string) string {
	out, err := run(dir, 5*time.Second, "log", "-1", "--format=%cI")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// Head is the commit HEAD points at.
func Head(dir string) (string, error) {
	out, err := run(dir, 5*time.Second, "rev-parse", "HEAD")
	return strings.TrimSpace(out), err
}

// RefExists reports whether a full ref name (refs/heads/x, refs/remotes/origin/x) exists.
func RefExists(dir, ref string) bool {
	_, err := run(dir, 10*time.Second, "rev-parse", "--verify", "--quiet", ref)
	return err == nil
}

// RunsLocalPrograms reports whether the repo's own git config makes a fetch run a program: core.gitProxy,
// or a credential helper that is anything but a plain helper name (git runs "!cmd", a path, or a name with
// arguments through the shell).
func RunsLocalPrograms(dir string) bool {
	// --null keeps a value with line breaks whole; scopes local and worktree are the repo's own (and what they
	// include), the user's global config is theirs
	out, _ := run(dir, 5*time.Second, "config", "--show-scope", "--null", "--includes", "--get-regexp", `^(credential\..*helper|core\.gitproxy)$`)
	f := strings.Split(out, "\x00")
	for i := 0; i+1 < len(f); i += 2 {
		if f[i] != "local" && f[i] != "worktree" {
			continue
		}
		k, v, _ := strings.Cut(f[i+1], "\n")
		if strings.HasPrefix(k, "core.") || !plainHelper.MatchString(v) {
			return true
		}
	}
	return false
}

var plainHelper = regexp.MustCompile(`^[A-Za-z0-9._-]*$`) // osxkeychain, manager, store, "" (clears the list)

// Ignored reports whether git ignores file (relative to dir).
func Ignored(dir, file string) bool {
	_, err := run(dir, 10*time.Second, "check-ignore", "-q", "--", file)
	return err == nil
}

// WorktreeRepair renews the links between the project in dir and its worktrees after either was moved.
func WorktreeRepair(dir string, worktrees ...string) error {
	_, err := run(dir, 20*time.Second, append([]string{"worktree", "repair"}, worktrees...)...)
	return err
}
