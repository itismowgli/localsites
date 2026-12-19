package engine

import (
	"log"
	"time"

	"github.com/localsites/localsites/internal/gitops"
)

// GitParams are the inputs of the git methods (each uses only what it needs).
type GitParams struct {
	Name        string
	Lines       int
	Message     string
	File        string
	Files       []string
	SetUpstream bool
	Stash       bool
}

// Git runs a git panel action for a project (see package gitops for the safety rules).
func (e *Engine) Git(method, folder string, p GitParams) (any, error) {
	s, err := e.site(folder)
	if err != nil {
		return nil, err
	}
	dir, name := s.Path, p.Name
	switch method {
	case "git.hosting":
		return gitops.GetHosting(dir)
	case "git.pull_requests":
		return gitops.PullRequests(dir)
	case "git.status":
		return gitops.GetStatus(dir)
	case "git.branches":
		return gitops.Branches(dir)
	case "git.log":
		return gitops.Log(dir, p.Lines)
	case "git.fetch":
		return map[string]string{"log": "Fetched"}, gitops.Fetch(dir)
	case "git.pull":
		return gitops.SmartPull(dir, p.Stash)
	case "git.checkout":
		return map[string]string{"log": "Switched to " + name}, gitops.Checkout(dir, name)
	case "git.branch":
		return map[string]string{"log": "Created and switched to " + name}, gitops.CreateBranch(dir, name)
	case "git.push":
		return gitops.Push(dir, p.SetUpstream)
	case "git.commit":
		msg, err := gitops.MakeCommit(dir, p.Message, p.Files)
		return map[string]string{"log": msg}, err
	case "git.stash":
		msg, err := gitops.StashPush(dir, p.Message)
		return map[string]string{"log": msg}, err
	case "git.stash_pop":
		msg, conflicts, err := gitops.StashPop(dir)
		return map[string]any{"log": msg, "conflicts": conflicts}, err
	case "git.stash_list":
		return gitops.StashList(dir)
	case "git.discard":
		msg, err := gitops.Discard(dir, p.Files)
		return map[string]string{"log": msg}, err
	case "git.diff":
		return gitops.Diff(dir, p.File)
	}
	return nil, nil
}

// AutoFetch fetches every switched-on project that has a remote, one after the other and quietly.
// It never pulls or changes files. Does nothing when the setting is off.
func (e *Engine) AutoFetch() int {
	if e.Store.Get().Settings.GitNoAutoFetch {
		return 0
	}
	n := 0
	for _, s := range e.Sites() {
		if !s.Enabled || s.Path == "" || !gitops.IsRepo(s.Path) || !gitops.HasRemote(s.Path) {
			continue
		}
		if gitops.RunsLocalPrograms(s.Path) {
			log.Printf("git fetch %s: skipped, its git config runs a program", s.Folder)
			continue
		}
		if e.Store.Get().Settings.GitNoAutoFetch {
			break // turned off while fetching
		}
		if err := gitops.Fetch(s.Path); err != nil {
			log.Printf("git fetch %s: %v", s.Folder, err)
			continue
		}
		n++
	}
	return n
}

// AutoFetchLoop runs AutoFetch every 10 minutes (the first run waits a minute so startup stays quiet).
func (e *Engine) AutoFetchLoop() {
	time.Sleep(time.Minute)
	for {
		e.AutoFetch()
		time.Sleep(10 * time.Minute)
	}
}
