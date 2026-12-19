package engine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/localsites/localsites/internal/config"
	"github.com/localsites/localsites/internal/paths"
	"github.com/localsites/localsites/internal/runtime"
)

// PHPForDir answers "which PHP should a terminal command in dir use?" without the service:
// the project's saved PHP, then localsites.yaml, then composer.json, then the default PHP, then the
// newest installed. project is the project's folder ID, or "" when dir is in no project.
func PHPForDir(p paths.Paths, dir string) (version, bin, project string, err error) {
	cfg := config.Defaults(p.Home)
	if _, statErr := os.Stat(filepath.Join(p.Config, "localsites.json")); statErr == nil {
		store, err := config.Open(p.Config, p.Home)
		if err != nil {
			return "", "", "", err
		}
		cfg = store.Get()
	}
	var installed []string
	for _, v := range runtime.PHPVersions() {
		installed = append(installed, v.Version)
	}
	version, project = resolvePHP(cfg, dir, installed)
	if version == "" {
		return "", "", project, errors.New("no PHP is installed")
	}
	php, ok := runtime.FindPHP(version)
	if !ok {
		return version, "", project, errors.New("PHP " + version + " is not installed")
	}
	return version, php.CLI, project, nil
}

// resolvePHP picks the PHP version for dir from the config and the installed versions (oldest first).
func resolvePHP(cfg config.Config, dir string, installed []string) (version, project string) {
	has := func(v string) bool {
		for _, i := range installed {
			if i == v {
				return true
			}
		}
		return false
	}
	fallback := ""
	if len(installed) > 0 {
		fallback = installed[len(installed)-1]
	}
	if d := cfg.Settings.DefaultPHP; has(d) {
		fallback = d
	}
	real := realPath(dir)
	var best candidate
	for _, c := range scanRoots(cfg.Settings.Roots) {
		cp := realPath(c.Path)
		if (real == cp || strings.HasPrefix(real, cp+string(filepath.Separator))) && len(cp) > len(best.Path) {
			best = c
			best.Path = cp
		}
	}
	if best.ID == "" {
		return fallback, ""
	}
	if s, ok := cfg.Sites[best.ID]; ok {
		version = s.PHP
	}
	if ps, _ := config.LoadProject(best.Path, cfg.Settings.TLD); ps != nil && ps.PHP != "" {
		version = ps.PHP // localsites.yaml wins over the saved setting, as in Sites()
	}
	if version == "" {
		version = pickPHP(detectCached(best.Path).PHPReq, installed)
	}
	if version == "" {
		version = fallback
	}
	return version, best.ID
}

func realPath(p string) string {
	if p == "" {
		return "" // not the daemon's own folder, which filepath.Abs would give
	}
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}
