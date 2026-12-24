package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/localsites/localsites/internal/api"
	"github.com/localsites/localsites/internal/engine"
	"github.com/localsites/localsites/internal/paths"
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
// from MAMP, localsites.yaml, composer.json). It never starts the service, and never holds php up: no answer
// within serviceWait counts as none. bin is "" when dir is in no project.
func phpFromService(dir string) (version, bin, project, sock string, err error) {
	if abs, e := filepath.Abs(dir); e == nil {
		dir = abs
	}
	type answer struct {
		a   engine.PHPAnswer
		err error
	}
	got := make(chan answer, 1)
	go func() {
		var r answer
		c, err := api.Dial(paths.Default())
		if err == nil {
			var b json.RawMessage
			if b, err = c.Call("sites.which_php", map[string]string{"dir": dir}); err == nil {
				err = json.Unmarshal(b, &r.a)
			}
		}
		r.err = err
		got <- r
	}()
	select {
	case r := <-got:
		return r.a.Version, r.a.Bin, r.a.Project, r.a.MySQLSocket, r.err
	case <-time.After(serviceWait):
		return "", "", "", "", errors.New("LocalSites didn't answer in time")
	}
}

var serviceWait = 2 * time.Second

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
