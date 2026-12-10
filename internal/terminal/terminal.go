// Package terminal sets up "php", "composer" and "localsites" for the person's terminal: small shims in
// one folder that they put on their PATH. Startup files are only read, never written.
package terminal

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Result is what Setup did.
type Result struct {
	BinDir    string   `json:"bin_dir"`
	PathLine  string   `json:"path_line"`
	Installed []string `json:"installed"`
}

// Status says whether the shims exist and whether the folder is on the PATH of the login shell.
type Status struct {
	BinDir    string   `json:"bin_dir"`
	PathLine  string   `json:"path_line"`
	Installed []string `json:"installed"`
	OnPath    bool     `json:"on_path"`
	CLI       string   `json:"cli,omitempty"`
}

var names = []string{"localsites", "php", "composer"}

func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// realCommand is the sh snippet that finds a command on PATH without our own shim folder.
const realCommand = `real() { PATH=$(printf %s "$PATH" | tr ':' '\n' | grep -vxF "$SHIMS" | paste -sd: -) command -v "$1"; }`

// PathLine is the line to add to a shell startup file.
func PathLine(bin string) string { return `export PATH="` + bin + `:$PATH"` }

// shimTexts are the php and composer shims. The CLI answers once per run with the PHP binary and, inside a
// project whose MySQL socket exists, that socket: PHP then reaches the project's MySQL when its config says
// "localhost" (PHP-FPM gets the same setting per project).
func shimTexts(bin, cli string) map[string]string {
	head := "#!/bin/sh\n# Written by \"localsites shell-setup\". Uses the PHP version of the project you are in.\nSHIMS=" + shQuote(bin) + "\n" + realCommand + "\n"
	phpLookup := "{ IFS= read -r PHP; IFS= read -r SOCK; } <<EOF\n$(" + shQuote(cli) + " which-php --socket 2>/dev/null)\nEOF\n[ -x \"$PHP\" ] || PHP=$(real php)\n"
	run := func(target string) string { // target: "" for php, or the composer script
		return "if [ -S \"$SOCK\" ]; then exec \"$PHP\" -d \"mysqli.default_socket=$SOCK\" -d \"pdo_mysql.default_socket=$SOCK\" " + target + "\"$@\"; fi\n" +
			"exec \"$PHP\" " + target + "\"$@\"\n"
	}
	return map[string]string{
		"php": head + phpLookup + run(""),
		"composer": head + phpLookup +
			"COMPOSER=$(real composer)\n" +
			"for c in /opt/homebrew/bin/composer /usr/local/bin/composer; do [ -n \"$COMPOSER\" ] || { [ -x \"$c\" ] && COMPOSER=$c; }; done\n" +
			"[ -n \"$COMPOSER\" ] || { echo \"composer is not installed (brew install composer)\" >&2; exit 127; }\n" +
			run("\"$COMPOSER\" "),
	}
}

// Refresh rewrites the shims of someone who set them up earlier when this version's text differs (an
// upgrade). It never creates them for someone who didn't.
func Refresh(bin, cli string) {
	if cli == "" {
		return
	}
	installed := false // any of the files Setup writes: one write that failed must not hide the rest
	for _, name := range []string{"php", "composer", "localsites"} {
		if _, err := os.Lstat(filepath.Join(bin, name)); err == nil {
			installed = true
		}
	}
	if !installed {
		return
	}
	for name, text := range shimTexts(bin, cli) { // both, so a write that failed half way is retried
		if b, err := os.ReadFile(filepath.Join(bin, name)); err != nil || string(b) != text {
			_, _ = Setup(bin, cli)
			return
		}
	}
}

// Setup writes the php and composer shims and a localsites link to cli into bin. Running it again
// replaces whatever is there.
func Setup(bin, cli string) (Result, error) {
	if cli == "" {
		return Result{}, errors.New("can't find the localsites program")
	}
	if _, err := os.Stat(cli); err != nil {
		return Result{}, errors.New("can't find the localsites program at " + cli)
	}
	if err := os.MkdirAll(bin, 0o755); err != nil {
		return Result{}, err
	}
	shims := shimTexts(bin, cli)
	link := filepath.Join(bin, "localsites")
	_ = os.Remove(link)
	if err := os.Symlink(cli, link); err != nil {
		return Result{}, err
	}
	for _, name := range []string{"php", "composer"} {
		p := filepath.Join(bin, name)
		_ = os.Remove(p) // a stale shim, or a symlink we must not write through
		if err := os.WriteFile(p, []byte(shims[name]), 0o755); err != nil {
			return Result{}, err
		}
	}
	return Result{BinDir: bin, PathLine: PathLine(bin), Installed: append([]string{}, names...)}, nil
}

// StatusOf reports the state of bin; home is where the startup files are read from.
func StatusOf(bin, home string) Status {
	s := Status{BinDir: bin, PathLine: PathLine(bin), Installed: []string{}}
	for _, n := range names {
		if _, err := os.Stat(filepath.Join(bin, n)); err == nil {
			s.Installed = append(s.Installed, n)
		}
	}
	if t, err := os.Readlink(filepath.Join(bin, "localsites")); err == nil {
		s.CLI = t
	}
	s.OnPath = OnPath(bin, home)
	return s
}

// OnPath reports whether a login-shell startup file mentions bin (also written as ~/… or $HOME/…).
func OnPath(bin, home string) bool {
	forms := []string{bin}
	if home != "" && strings.HasPrefix(bin, home+string(filepath.Separator)) {
		rel := strings.TrimPrefix(bin, home)
		forms = append(forms, "~"+rel, "$HOME"+rel, "${HOME}"+rel)
	}
	for _, f := range []string{".zshenv", ".zprofile", ".zshrc", ".bash_profile", ".bashrc", ".profile", ".config/fish/config.fish"} {
		b, err := os.ReadFile(filepath.Join(home, f))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(b), "\n") {
			if t := strings.TrimSpace(line); strings.HasPrefix(t, "#") {
				continue
			}
			for _, form := range forms {
				if strings.Contains(line, form) {
					return true
				}
			}
		}
	}
	return false
}

// BundledCLI finds the CLI that ships with the running program: next to the app in
// LocalSites.app/Contents/Resources/bin, or the running program itself when it is the CLI.
func BundledCLI() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	p := filepath.Join(filepath.Dir(exe), "..", "Resources", "bin", "localsites")
	if _, err := os.Stat(p); err == nil {
		return filepath.Clean(p)
	}
	// not the Mac app's own LocalSites (same name on a case-insensitive disk): run by that name it opens the window
	if filepath.Base(filepath.Dir(exe)) != "MacOS" && (strings.EqualFold(filepath.Base(exe), "localsites") || strings.HasPrefix(filepath.Base(exe), "localsites-")) {
		return exe
	}
	p = filepath.Join(filepath.Dir(exe), "localsites")
	if _, err := os.Stat(p); err == nil {
		return p
	}
	return ""
}
