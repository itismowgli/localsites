package gitops

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// Stash is one entry of the stash list.
type Stash struct {
	Ref     string `json:"ref"`
	Message string `json:"message"`
	When    string `json:"when"`
}

// PullResult says what a smart pull did.
type PullResult struct {
	Log        string `json:"log"`
	NeedsStash bool   `json:"needs_stash,omitempty"` // dirty tree and the caller didn't allow stashing
	Conflicts  bool   `json:"conflicts,omitempty"`   // the stash didn't apply cleanly afterwards
}

// PushResult says how a push ended. A refused push is a result, not an error.
type PushResult struct {
	Log      string `json:"log"`
	Rejected bool   `json:"rejected,omitempty"`
	Message  string `json:"message,omitempty"`
}

// cleanPaths accepts only relative paths inside the repository.
func cleanPaths(files []string) ([]string, error) {
	var out []string
	for _, f := range files {
		c := filepath.ToSlash(filepath.Clean(f))
		if f == "" || filepath.IsAbs(f) || c == ".." || strings.HasPrefix(c, "../") || strings.ContainsRune(f, 0) {
			return nil, errors.New("that file is outside the project")
		}
		out = append(out, c)
	}
	return out, nil
}

func remoteFor(dir string) string {
	out, _ := run(dir, 5*time.Second, "remote")
	f := strings.Fields(out)
	for _, r := range f {
		if r == "origin" {
			return r
		}
	}
	if len(f) > 0 {
		return f[0]
	}
	return ""
}

// HasRemote reports whether the repository has any remote.
func HasRemote(dir string) bool { return remoteFor(dir) != "" }

// Push sends the current branch. With setUpstream (or no upstream yet) it publishes it as origin/<branch>.
func Push(dir string, setUpstream bool) (PushResult, error) {
	st, err := GetStatus(dir)
	if err != nil {
		return PushResult{}, err
	}
	if st.Detached {
		return PushResult{}, errors.New("you're not on a branch. Switch to one first")
	}
	remote := remoteFor(dir)
	if remote == "" {
		return PushResult{}, errors.New("this project has no remote to push to")
	}
	args := []string{"push", "--quiet"}
	if st.Upstream == "" || setUpstream {
		args = append(args, "-u", remote, st.Branch)
	}
	if _, _, err := runX(dir, 120*time.Second, args...); err != nil {
		if err.Error() == ErrRejected.Error() {
			return PushResult{Rejected: true, Message: "The remote has newer commits. Pull first."}, nil
		}
		return PushResult{}, err
	}
	return PushResult{Log: "Pushed " + st.Branch}, nil
}

// MakeCommit commits the given files (empty = everything, new files included).
func MakeCommit(dir, message string, files []string) (string, error) {
	message = strings.TrimSpace(message)
	if message == "" {
		return "", errors.New("write a message for the commit")
	}
	paths, err := cleanPaths(files)
	if err != nil {
		return "", err
	}
	args := []string{"commit", "--no-gpg-sign", "-m", message}
	if len(paths) == 0 {
		if _, err := run(dir, 30*time.Second, "add", "-A"); err != nil {
			return "", err
		}
	} else {
		if _, err := run(dir, 30*time.Second, append([]string{"--literal-pathspecs", "add", "-A", "--"}, paths...)...); err != nil {
			return "", err
		}
		args = append(args, "--")
		args = append(args, paths...)
	}
	if _, stderr, err := runX(dir, 60*time.Second, args...); err != nil {
		if strings.Contains(stderr, "Please tell me who you are") || strings.Contains(stderr, "empty ident") {
			return "", errors.New("git doesn't know who you are. Set user.name and user.email in Terminal first")
		}
		return "", err
	}
	return "Committed", nil
}

// StashPush saves uncommitted changes (new files too) and cleans the tree.
func StashPush(dir, message string) (string, error) {
	st, err := GetStatus(dir)
	if err != nil {
		return "", err
	}
	if st.Clean {
		return "", errors.New("there's nothing to stash")
	}
	args := []string{"stash", "push", "--include-untracked"}
	if m := strings.TrimSpace(message); m != "" {
		args = append(args, "-m", m)
	}
	if _, err := run(dir, 60*time.Second, args...); err != nil {
		return "", err
	}
	return "Stashed your changes", nil
}

// StashPop restores the newest stash. conflicts is true when it didn't apply cleanly (git keeps the stash then).
func StashPop(dir string) (log string, conflicts bool, err error) {
	if l, _ := StashList(dir); len(l) == 0 {
		return "", false, errors.New("there are no stashed changes")
	}
	out, stderr, err := runX(dir, 60*time.Second, "stash", "pop")
	if err != nil {
		if strings.Contains(out+stderr, "CONFLICT") || strings.Contains(out+stderr, "conflict") {
			return "Restored with conflicts. Fix them in your editor", true, nil
		}
		return "", false, err
	}
	return "Restored your stashed changes", false, nil
}

// StashList lists stashes, newest first.
func StashList(dir string) ([]Stash, error) {
	out, err := run(dir, 10*time.Second, "stash", "list", "--format=%gd%x1f%s%x1f%cr")
	if err != nil {
		return nil, err
	}
	list := []Stash{}
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Split(l, "\x1f")
		if len(f) == 3 {
			list = append(list, Stash{Ref: f[0], Message: f[1], When: f[2]})
		}
	}
	return list, nil
}

// Discard throws away the uncommitted changes of the given files (untracked files are deleted). It can't be undone.
func Discard(dir string, files []string) (string, error) {
	paths, err := cleanPaths(files)
	if err != nil {
		return "", err
	}
	if len(paths) == 0 {
		return "", errors.New("choose the files to discard")
	}
	st, err := GetStatus(dir)
	if err != nil {
		return "", err
	}
	known := map[string]string{}
	for _, f := range st.Files {
		known[f.Path] = f.Status
	}
	var tracked, untracked []string
	for _, p := range paths {
		s, ok := known[p]
		switch {
		case !ok:
			return "", fmt.Errorf("%s has no changes", p)
		case s == "untracked":
			untracked = append(untracked, p)
		default:
			tracked = append(tracked, p)
		}
	}
	if len(tracked) > 0 {
		if _, err := run(dir, 30*time.Second, append([]string{"--literal-pathspecs", "restore", "--source=HEAD", "--staged", "--worktree", "--"}, tracked...)...); err != nil {
			return "", err
		}
	}
	if len(untracked) > 0 {
		if _, err := run(dir, 30*time.Second, append([]string{"--literal-pathspecs", "clean", "-f", "--"}, untracked...)...); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("Discarded changes in %d file(s)", len(paths)), nil
}

// DiffResult is the text diff of one file.
type DiffResult struct {
	Text      string `json:"text"`
	Truncated bool   `json:"truncated,omitempty"`
}

const diffCap = 200 << 10

// Diff shows one file's uncommitted changes (staged and not) as text, capped in size.
func Diff(dir, file string) (DiffResult, error) {
	paths, err := cleanPaths([]string{file})
	if err != nil {
		return DiffResult{}, err
	}
	st, err := GetStatus(dir)
	if err != nil {
		return DiffResult{}, err
	}
	untracked := false
	for _, f := range st.Files {
		if f.Path == paths[0] && f.Status == "untracked" {
			untracked = true
		}
	}
	var out string
	if untracked { // exit status 1 only means "there are differences"
		out, _, _ = runX(dir, 15*time.Second, "--literal-pathspecs", "diff", "--no-index", "--no-ext-diff", "--no-textconv", "--", "/dev/null", paths[0])
	} else if out, err = run(dir, 15*time.Second, "--literal-pathspecs", "diff", "HEAD", "--no-ext-diff", "--no-textconv", "--", paths[0]); err != nil {
		if out, err = run(dir, 15*time.Second, "--literal-pathspecs", "diff", "--cached", "--no-ext-diff", "--no-textconv", "--", paths[0]); err != nil {
			return DiffResult{}, err
		}
	}
	r := DiffResult{Text: out}
	if len(out) > diffCap {
		r.Text, r.Truncated = out[:diffCap], true
	}
	return r, nil
}

// SmartPull fast-forwards like Pull, but with uncommitted changes it asks first (NeedsStash) and,
// when allowed, stashes, pulls and restores them, reporting conflicts.
func SmartPull(dir string, stash bool) (PullResult, error) {
	st, err := GetStatus(dir)
	if err != nil {
		return PullResult{}, err
	}
	if st.Clean {
		msg, err := Pull(dir)
		return PullResult{Log: msg}, err
	}
	if !stash {
		return PullResult{NeedsStash: true}, nil
	}
	if st.Upstream == "" {
		return PullResult{}, errors.New("this branch has no upstream branch to pull from")
	}
	if _, err := StashPush(dir, "LocalSites: before pull"); err != nil {
		return PullResult{}, err
	}
	if _, err := run(dir, 120*time.Second, "pull", "--ff-only", "--quiet"); err != nil {
		_, _, _ = StashPop(dir) // put the work back; the pull error is what matters
		return PullResult{}, err
	}
	_, conflicts, err := StashPop(dir)
	if err != nil {
		return PullResult{Log: "Pulled, but your stashed changes could not be restored: " + err.Error(), Conflicts: true}, nil
	}
	after, _ := GetStatus(dir)
	msg := fmt.Sprintf("Pulled %d commit(s) into %s and restored your changes", st.Behind, after.Branch)
	if conflicts {
		msg = "Pulled, but your changes conflict with the new commits. Fix them in your editor"
	}
	return PullResult{Log: msg, Conflicts: conflicts}, nil
}
