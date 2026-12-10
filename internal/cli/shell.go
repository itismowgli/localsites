package cli

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/localsites/localsites/internal/api"
	"github.com/localsites/localsites/internal/engine"
	"github.com/localsites/localsites/internal/paths"
	"github.com/localsites/localsites/internal/runtime"
	"github.com/localsites/localsites/internal/terminal"
)

// projectAt returns the folder ID of the project whose path contains dir (the longest match).
func projectAt(sites []engine.SiteView, dir string) string {
	if r, err := filepath.EvalSymlinks(dir); err == nil {
		dir = r
	}
	best, id := "", ""
	for _, s := range sites {
		p := s.Path
		if r, err := filepath.EvalSymlinks(p); err == nil {
			p = r
		}
		if (dir == p || strings.HasPrefix(dir, p+string(filepath.Separator))) && len(p) > len(best) {
			best, id = p, s.Folder
		}
	}
	return id
}

// whichPHP prints the PHP binary for a folder. It reads the config directly, so it is fast and works
// when the service is not running.
func whichPHP(args []string) error {
	dir, withSocket := ".", false
	for _, a := range args {
		if a == "--socket" { // for the shims: the PHP binary, then the project's MySQL socket (an empty line outside a project)
			withSocket = true
		} else {
			dir = a
		}
	}
	version, bin, project, sock, err := phpFromService(dir)
	if err != nil || bin == "" {
		version, bin, project, err = engine.PHPForDir(paths.Default(), dir)
	}
	if err != nil {
		return err
	}
	if jsonOut {
		m := map[string]string{"version": version, "bin": bin, "project": project}
		if sock != "" {
			m["mysql_socket"] = sock
		}
		b, _ := json.Marshal(m)
		fmt.Println(string(b))
	} else if withSocket {
		fmt.Println(bin)
		fmt.Println(sock)
	} else {
		fmt.Println(bin)
	}
	return nil
}

// phpFromService asks the running service, which knows each project's effective PHP (saved, imported
// from MAMP, localsites.yaml, composer.json). It never starts the service; bin is "" when dir is in no project.
func phpFromService(dir string) (version, bin, project, sock string, err error) {
	c, err := api.Dial(paths.Default())
	if err != nil {
		return "", "", "", "", err
	}
	if abs, e := filepath.Abs(dir); e == nil {
		dir = abs
	}
	// The service answers from a recent project list (fast); an older service doesn't know the method
	if b, err := c.Call("sites.which_php", map[string]string{"dir": dir}); err == nil {
		var a engine.PHPAnswer
		if json.Unmarshal(b, &a) == nil {
			return a.Version, a.Bin, a.Project, a.MySQLSocket, nil
		}
	}
	b, err := c.Call("sites.list", nil)
	if err != nil {
		return "", "", "", "", err
	}
	var sites []engine.SiteView
	if err := json.Unmarshal(b, &sites); err != nil {
		return "", "", "", "", err
	}
	project = projectAt(sites, dir)
	for _, s := range sites {
		if s.Folder == project && s.PHP != "" {
			if php, ok := runtime.FindPHP(s.PHP); ok {
				return s.PHP, php.CLI, project, "", nil
			}
		}
	}
	return "", "", project, "", nil
}

// shellSetup writes the php and composer shims and a localsites link. It never edits a shell startup file.
func shellSetup(self string) error {
	r, err := terminal.Setup(paths.Default().Bin, self)
	if err != nil {
		return err
	}
	fmt.Println("Wrote localsites, php and composer to", r.BinDir)
	fmt.Println("Add this line to ~/.zshrc (or your shell's startup file), then open a new terminal:")
	fmt.Println()
	fmt.Println("  " + r.PathLine)
	return nil
}
