package gitops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/localsites/localsites/internal/platform"
)

// Hosting is what the code host knows about the current branch: open pull requests and recent CI runs.
// Read-only, through the GitHub CLI's own login.
type Hosting struct {
	Provider string `json:"provider"` // github
	Repo     string `json:"repo"`     // owner/name
	PRs      []PR   `json:"pull_requests"`
	Runs     []Run  `json:"runs"`
	Problem  string `json:"problem,omitempty"`
}

type PR struct {
	Number   int    `json:"number"`
	Title    string `json:"title"`
	URL      string `json:"url"`
	IsDraft  bool   `json:"isDraft"`
	Decision string `json:"reviewDecision"`

	// Only in PullRequests
	Author *struct {
		Login string `json:"login"`
	} `json:"author,omitempty"`
	Fork *bool `json:"isCrossRepository,omitempty"` // from another repository; nil when GitHub didn't say
}

type Run struct {
	Workflow   string `json:"workflowName"`
	Status     string `json:"status"`     // queued | in_progress | completed
	Conclusion string `json:"conclusion"` // success | failure | cancelled …
	URL        string `json:"url"`
	Created    string `json:"createdAt"`
}

// GHPath finds the GitHub CLI (tests replace it).
var GHPath = func() (string, bool) {
	for _, p := range append(platform.BrewBins(), "/usr/local/bin", "/usr/bin") {
		p = filepath.Join(p, "gh")
		if _, err := os.Stat(p); err == nil {
			return p, true
		}
	}
	return "", false
}

// GetHosting asks GitHub about the branch. The repository comes from the remote's web address, so SSH host
// aliases (git@personal:owner/repo) work too.
func GetHosting(dir string) (Hosting, error) {
	st, err := GetStatus(dir)
	if err != nil {
		return Hosting{}, err
	}
	repo := githubRepo(st.WebURL)
	if repo == "" {
		return Hosting{}, errors.New("pull requests and CI are shown for GitHub repositories")
	}
	h := Hosting{Provider: "github", Repo: repo}
	run := ghIn(dir)
	if run == nil {
		h.Problem = noGH
		return h, nil
	}
	if !st.Detached && st.Branch != "" {
		if out, err := run("pr", "list", "--repo", h.Repo, "--head", st.Branch, "--state", "open", "--json", "number,title,url,isDraft,reviewDecision"); err == nil {
			_ = json.Unmarshal(out, &h.PRs)
		} else {
			h.Problem = friendlyGH(err.Error(), h.Repo)
			return h, nil
		}
		if out, err := run("run", "list", "--repo", h.Repo, "--branch", st.Branch, "--limit", "3", "--json", "workflowName,status,conclusion,url,createdAt"); err == nil {
			_ = json.Unmarshal(out, &h.Runs)
		}
	}
	return h, nil
}

const noGH = "Install the GitHub CLI (brew install gh) and run “gh auth login” to see pull requests and CI here"

// githubRepo is owner/name of a web address on github.com, else "".
func githubRepo(web string) string {
	u, err := url.Parse(web)
	if err != nil || u.Host != "github.com" {
		return ""
	}
	return strings.Trim(u.Path, "/")
}

// ghIn runs the GitHub CLI in dir (nil when it isn't installed).
func ghIn(dir string) func(args ...string) ([]byte, error) {
	gh, ok := GHPath()
	if !ok {
		return nil
	}
	return func(args ...string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, gh, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1", "NO_COLOR=1")
		out, err := cmd.Output()
		if ee, ok := err.(*exec.ExitError); ok {
			return nil, errors.New(strings.TrimSpace(string(ee.Stderr)))
		}
		return out, err
	}
}

func originRepo(dir string) (string, error) {
	u, _ := run(dir, 5*time.Second, "config", "--get", "remote.origin.url")
	repo := githubRepo(WebURL(strings.TrimSpace(u)))
	if repo == "" {
		return "", errors.New("pull requests can be opened for projects whose origin is on GitHub")
	}
	return repo, nil
}

// PullRequests lists the open pull requests of the project's repository, newest first.
func PullRequests(dir string) (Hosting, error) {
	repo, err := originRepo(dir)
	if err != nil {
		return Hosting{}, err
	}
	h := Hosting{Provider: "github", Repo: repo, PRs: []PR{}}
	gh := ghIn(dir)
	if gh == nil {
		h.Problem = noGH
		return h, nil
	}
	out, err := gh("pr", "list", "--repo", repo, "--state", "open", "--limit", "50", "--json", "number,title,url,isDraft,reviewDecision,author,isCrossRepository")
	if err != nil {
		h.Problem = friendlyGH(err.Error(), repo)
		return h, nil
	}
	return h, json.Unmarshal(out, &h.PRs)
}

const prKey = "localsites-pull-request"

// PullRequestBranches are the local branches FetchPR made, and their pull requests.
func PullRequestBranches(dir string) map[string]int {
	out, _ := run(dir, 5*time.Second, "config", "--local", "--get-regexp", `^branch\..*\.`+prKey+`$`)
	m := map[string]int{}
	for _, l := range strings.Split(out, "\n") {
		if k, v, ok := strings.Cut(l, " "); ok {
			m[strings.TrimSuffix(strings.TrimPrefix(k, "branch."), "."+prKey)], _ = strconv.Atoi(v)
		}
	}
	return m
}

// FromPullRequest: is ref (a branch or commit) a fetched pull request's code, which no other branch of the project has?
func FromPullRequest(dir, ref string) bool {
	prs, from := PullRequestBranches(dir), false
	for b := range prs {
		if strings.EqualFold(ref, b) {
			return true
		}
		from = from || IsAncestor(dir, ref, b)
	}
	if !from {
		return false
	}
	out, _ := run(dir, 10*time.Second, "for-each-ref", "--format=%(refname)", "--contains="+ref, "refs/heads", "refs/remotes/origin")
	for _, r := range strings.Fields(out) {
		if prs[strings.TrimPrefix(r, "refs/heads/")] == 0 {
			return false
		}
	}
	return true
}

// FetchPR brings a pull request's commits into the local branch pr-<n>, with git and its own login. A branch
// left from before only moves forward; nothing is overwritten.
func FetchPR(dir string, n int) error {
	repo, err := originRepo(dir)
	if err != nil {
		return err
	}
	if n < 1 {
		return errors.New("that isn't a pull request number")
	}
	branch := fmt.Sprintf("pr-%d", n)
	ref := fmt.Sprintf("refs/pull/%d/head", n)
	_, msg, err := runX(dir, 2*time.Minute, "fetch", "--no-tags", "--no-recurse-submodules", "origin", ref+":refs/heads/"+branch)
	switch {
	case err == nil:
		// remembered with the branch (git forgets both together), see FromPullRequest
		_, err = run(dir, 5*time.Second, "config", "branch."+branch+"."+prKey, strconv.Itoa(n))
		return err
	case strings.Contains(msg, "couldn't find remote ref"):
		return fmt.Errorf("there is no pull request #%d in %s", n, repo)
	case strings.Contains(msg, "[rejected]"):
		if out, err := run(dir, time.Minute, "ls-remote", "origin", ref); err == nil {
			if f := strings.Fields(out); len(f) > 0 && IsAncestor(dir, f[0], branch) {
				return nil // the branch has everything, and commits of the person's own on top
			}
		}
		return fmt.Errorf("pull request #%d no longer fits your branch %s: its author rewrote it, or you both added commits. To get the new version, rename or delete the branch %s first", n, branch, branch)
	case strings.Contains(msg, "refusing to fetch into"):
		return fmt.Errorf("%s is already open in another folder", branch)
	}
	return err
}

func friendlyGH(msg, repo string) string {
	switch {
	case strings.Contains(msg, "auth login") || strings.Contains(msg, "not logged"):
		return "Sign the GitHub CLI in once: gh auth login"
	case strings.Contains(msg, "Could not resolve") || strings.Contains(msg, "not found"):
		return "The GitHub CLI's account can't see " + repo + " (it may belong to another of your accounts)"
	}
	return msg
}
