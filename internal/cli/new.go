package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/localsites/localsites/internal/api"
	"github.com/localsites/localsites/internal/engine"
)

const newUsage = "usage: localsites new <name> --type laravel|wordpress|nextjs|php|static [--php 8.3] [--db]\n" +
	"       localsites new <name> --git <url> [--branch x] [--db]\n" +
	"       localsites new --folder <path>"

// newProject starts a project and prints its steps as they finish. It fails (non-zero exit) when a step fails.
func newProject(c *api.Client, a []string) error {
	req := map[string]any{}
	name := ""
	for i := 0; i < len(a); i++ {
		val := func() (string, error) {
			if i++; i >= len(a) {
				return "", errors.New(newUsage)
			}
			return a[i], nil
		}
		var v string
		var err error
		switch a[i] {
		case "--type":
			if v, err = val(); err == nil {
				req["source"], req["kind"] = "empty", v
			}
		case "--git":
			if v, err = val(); err == nil {
				req["source"], req["git_url"] = "git", v
			}
		case "--branch":
			if v, err = val(); err == nil {
				req["branch"] = v
			}
		case "--folder":
			if v, err = val(); err == nil {
				req["source"], req["folder_path"] = "folder", v
			}
		case "--php":
			if v, err = val(); err == nil {
				req["php"] = v
			}
		case "--db":
			req["database"] = true
		default:
			if strings.HasPrefix(a[i], "-") || name != "" {
				return errors.New(newUsage)
			}
			name = a[i]
		}
		if err != nil {
			return err
		}
	}
	if name != "" {
		req["name"] = name
	}
	switch req["source"] {
	case "empty", "git":
		if name == "" && req["source"] == "empty" {
			return errors.New(newUsage)
		}
	case "folder":
	default:
		return errors.New(newUsage)
	}
	b, err := c.Call("projects.new", req)
	if err != nil {
		return err
	}
	var started struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(b, &started)
	return followNew(c, started.ID)
}

func followNew(c *api.Client, id string) error {
	shown := map[string]string{}
	for {
		b, err := c.Call("projects.new_status", map[string]any{"id": id})
		if err != nil {
			return err
		}
		if jsonOut && !strings.Contains(string(b), `"state":"running"`) {
			_ = printJSON(b)
		}
		var j engine.Job
		_ = json.Unmarshal(b, &j)
		for _, s := range j.Steps {
			key := s.State + "|" + s.Detail
			if shown[s.ID] == key || s.State == "pending" {
				continue
			}
			shown[s.ID] = key
			if jsonOut {
				continue
			}
			mark := map[string]string{"running": "...", "done": "ok ", "failed": "ERR", "skipped": "-- "}[s.State]
			line := fmt.Sprintf("%s %s", mark, s.Label)
			if s.Detail != "" {
				line += ": " + s.Detail
			}
			fmt.Println(line)
		}
		switch j.State {
		case "done":
			if !jsonOut {
				fmt.Printf("Ready: %s\n", j.URL)
			}
			return nil
		case "failed":
			if !jsonOut && j.LogTail != "" {
				fmt.Println(j.LogTail)
			}
			return fmt.Errorf("could not finish %s (see: localsites logs site-install %s)", j.Folder, j.Folder)
		}
		time.Sleep(time.Second)
	}
}
