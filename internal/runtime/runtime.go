// Package runtime finds the server software LocalSites runs: PHP, Apache, MySQL.
// macOS and Linux use Homebrew, Windows the makers' own files (package programs).
package runtime

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/localsites/localsites/internal/platform"
	"github.com/localsites/localsites/internal/programs"
)

// brewPrefixes are where Homebrew lives on this system (tests replace it).
var brewPrefixes = platform.BrewPrefixes()

// PHP is one installed PHP version.
type PHP struct {
	Version string `json:"version"` // "8.5"
	Full    string `json:"full"`    // "8.5.12"
	FPM     string `json:"fpm"`
	CLI     string `json:"cli"`
	Warning string `json:"warning,omitempty"`
}

// phpSecurityEnd: when security fixes end (php.net/supported-versions.php and php.net/eol.php, read 2026-12-25).
var phpSecurityEnd = map[string]string{"5.6": "2018-12-31", "7.0": "2019-01-10", "7.1": "2019-12-01", "7.2": "2020-11-30", "7.3": "2021-12-06", "7.4": "2022-11-28",
	"8.0": "2023-11-26", "8.1": "2025-12-31", "8.2": "2026-12-31", "8.3": "2027-12-31", "8.4": "2028-12-31", "8.5": "2029-12-31", "8.6": "2030-12-31"}

// PHPSupport says how long version gets security fixes, in words; "" when that isn't known.
func PHPSupport(version string, now time.Time) string {
	end, err := time.Parse(time.DateOnly, phpSecurityEnd[version])
	switch {
	case err != nil:
		return ""
	case now.After(end.AddDate(0, 0, 1)):
		return "no security fixes since " + end.Format("January 2006")
	}
	return "security fixes until " + end.Format("January 2006")
}

// BrokenPHP is an installed PHP build that can't start (usually a library Homebrew removed).
type BrokenPHP struct {
	Version string `json:"version"` // from the folder name: "7.2"
	Path    string `json:"path"`
	Reason  string `json:"reason"` // "libXpm.4.dylib is missing"
	Fix     string `json:"fix"`    // a command
}

var (
	phpOnce   sync.Mutex
	phpCache  []PHP
	phpBroken []BrokenPHP
	phpSig    string
	verRe     = regexp.MustCompile(`^\d+\.\d+\.\d+`)
)

// PHPVersions lists usable PHP versions, oldest first. Results are cached for a minute.
func PHPVersions() []PHP {
	phpOnce.Lock()
	defer phpOnce.Unlock()
	// Probing runs every PHP binary, so only redo it when the installed builds change (brew install/upgrade)
	sig := phpSignature()
	if phpCache != nil && sig == phpSig {
		return phpCache
	}
	if list, broken, ok := readPHPCache(sig); ok { // another process probed them recently: each probe runs a PHP
		phpCache, phpBroken, phpSig = list, broken, sig
		return list
	}
	seen := map[string]PHP{}
	var broken []BrokenPHP
	for _, build := range phpBuilds() {
		dir, fpm, cli := build.dir, build.fpm, build.cli
		if !isExec(fpm) || !isExec(cli) {
			continue
		}
		if b, ok := knownBroken(dir, fpm); ok {
			broken = append(broken, b)
			continue // don't start it again: each try leaves a macOS crash report
		}
		full, startErr := runCombined(cli, "-n", "-r", "echo PHP_VERSION;")
		if !verRe.MatchString(full) {
			b := brokenBuild(dir, cli, startErr+full)
			broken = append(broken, b)
			rememberBroken(dir, fpm, b)
			continue
		}
		mm := strings.Join(strings.SplitN(full, ".", 3)[:2], ".")
		if _, dup := seen[mm]; dup && (filepath.Base(dir) == "php" || goruntime.GOOS == "windows") {
			continue // prefer the versioned php@X.Y path; on Windows the newest comes first
		}
		p := PHP{Version: mm, Full: verRe.FindString(full), FPM: fpm, CLI: cli}
		// startup warnings go to stdout for the CLI, so read both streams
		if out, errOut := runCombined(cli, "-v"); strings.Contains(out+errOut, "Unable to load") || strings.Contains(out+errOut, "Warning") {
			p.Warning = extensionWarning(out+errOut, dir)
		}
		seen[mm] = p
	}
	list := make([]PHP, 0, len(seen))
	for _, p := range seen {
		list = append(list, p)
	}
	sort.Slice(list, func(i, j int) bool { return versionLess(list[i].Version, list[j].Version) })
	phpCache, phpBroken, phpSig = list, broken, sig
	writePHPCache(sig, list, broken)
	return list
}

// The probe above starts every installed PHP (about 100 ms each), which a command that runs on every `php`
// in a terminal (`localsites which-php`) can't afford. Processes share the result in the user's cache folder;
// it is used while the installed builds are the same (phpSignature) and for at most six hours.
type phpCacheFile struct {
	Sig    string      `json:"sig"`
	At     time.Time   `json:"at"`
	List   []PHP       `json:"list"`
	Broken []BrokenPHP `json:"broken"`
}

func phpCachePath() string {
	if testing.Testing() {
		return ""
	}
	d, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(d, "LocalSites", "php-versions.json")
}

func readPHPCache(sig string) ([]PHP, []BrokenPHP, bool) {
	p := phpCachePath()
	if p == "" || sig == "" {
		return nil, nil, false
	}
	b, err := os.ReadFile(p)
	var f phpCacheFile
	if err != nil || json.Unmarshal(b, &f) != nil || f.Sig != sig || time.Since(f.At) > 6*time.Hour || f.List == nil {
		return nil, nil, false
	}
	for _, v := range f.List { // a build removed since then: probe again
		if !isExec(v.CLI) || !isExec(v.FPM) {
			return nil, nil, false
		}
	}
	return f.List, f.Broken, true
}

func writePHPCache(sig string, list []PHP, broken []BrokenPHP) {
	p := phpCachePath()
	if p == "" {
		return
	}
	b, err := json.Marshal(phpCacheFile{Sig: sig, At: time.Now(), List: list, Broken: broken})
	if err != nil || os.MkdirAll(filepath.Dir(p), 0o755) != nil {
		return
	}
	tmp := p + "." + strconv.Itoa(os.Getpid())
	if os.WriteFile(tmp, b, 0o644) == nil {
		_ = os.Rename(tmp, p)
	}
}

// BrokenPHPVersions lists installed PHP builds that can't start.
func BrokenPHPVersions() []BrokenPHP {
	PHPVersions()
	phpOnce.Lock()
	defer phpOnce.Unlock()
	return append([]BrokenPHP(nil), phpBroken...)
}

var (
	missingLib = regexp.MustCompile(`Library not loaded: (\S+)`) // macOS (dyld)
	// Linux (ld.so): "error while loading shared libraries: libicuuc.so.77: cannot open shared object file"
	missingSo  = regexp.MustCompile(`(lib[^\s/():]+\.so[.\d]*): cannot open shared object file`)
	failedExt  = regexp.MustCompile(`Unable to load dynamic library '([^']+)'`)
	optFormula = regexp.MustCompile(`/opt/([A-Za-z0-9@._+-]+)/lib/`)
)

// brokenBuild explains why a PHP build didn't start, from dyld's message.
func brokenBuild(dir, cli, out string) BrokenPHP {
	formula := filepath.Base(dir) // php@7.2
	b := BrokenPHP{Version: strings.TrimPrefix(formula, "php@"), Path: cli, Reason: "it doesn't start", Fix: reinstall(dir)}
	if formula == "php" {
		b.Version = "latest"
	}
	if m := missingLib.FindStringSubmatch(out); m != nil {
		b.Reason = filepath.Base(m[1]) + " is missing"
		if f := optFormula.FindStringSubmatch(m[1]); f != nil {
			b.Reason = filepath.Base(m[1]) + " (from " + f[1] + ") is missing"
		}
	} else if m := missingSo.FindStringSubmatch(out); m != nil {
		b.Reason = m[1] + " is missing"
	}
	return b
}

// reinstall is the command that rebuilds a PHP install against the libraries Homebrew has now. A
// reinstall works even when the missing library was retired (icu4c@77, libjpeg 9), where installing
// the library can't. PHP from a third-party tap (shivammathur/php) has to be trusted first.
func reinstall(dir string) string {
	formula := filepath.Base(dir)
	var receipt struct {
		Source struct {
			Tap string `json:"tap"`
		} `json:"source"`
	}
	if b, err := os.ReadFile(filepath.Join(dir, "INSTALL_RECEIPT.json")); err == nil && json.Unmarshal(b, &receipt) == nil {
		if tap := receipt.Source.Tap; tap != "" && tap != "homebrew/core" && validTap.MatchString(tap) {
			full := tap + "/" + formula
			return "brew trust " + tap + " && brew reinstall " + full
		}
	}
	return "brew reinstall " + formula
}

var validTap = regexp.MustCompile(`^[A-Za-z0-9_-]+/[A-Za-z0-9_-]+$`)

// extensionWarning names the extensions that fail to load and, when it can tell, the missing library.
func extensionWarning(out, dir string) string {
	fix := reinstall(dir)
	var exts []string
	for _, m := range failedExt.FindAllStringSubmatch(out, -1) {
		exts = append(exts, strings.TrimSuffix(filepath.Base(m[1]), ".so"))
	}
	if len(exts) == 0 {
		return "PHP prints a warning when it starts. Run: " + fix
	}
	w := strings.Join(exts, ", ") + " can't load"
	if m := missingLib.FindStringSubmatch(out); m != nil { // the library dyld couldn't find, not the extension's own path
		if f := optFormula.FindStringSubmatch(m[1]); f != nil {
			w += " (" + f[1] + " is missing)"
		}
	} else if m := missingSo.FindStringSubmatch(out); m != nil {
		w += " (" + m[1] + " is missing)"
	}
	return w + ". Run: " + fix
}

// A build that crashed at launch is remembered for an hour (per build), so LocalSites, the CLI and
// the app don't start it again and again: macOS writes a crash report every time.
type brokenEntry struct {
	Key   string    `json:"key"`
	Until time.Time `json:"until"`
	B     BrokenPHP `json:"b"`
}

func brokenFile() string {
	d, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(d, "LocalSites", "php-broken.json")
}

func buildKey(dir, fpm string) string {
	real, _ := filepath.EvalSymlinks(dir)
	k := real
	if st, err := os.Stat(fpm); err == nil {
		k += "|" + st.ModTime().UTC().Format(time.RFC3339Nano)
	}
	return k
}

func readBroken() map[string]brokenEntry {
	m := map[string]brokenEntry{}
	if f := brokenFile(); f != "" {
		if b, err := os.ReadFile(f); err == nil {
			_ = json.Unmarshal(b, &m)
		}
	}
	return m
}

func knownBroken(dir, fpm string) (BrokenPHP, bool) {
	e, ok := readBroken()[dir]
	if !ok || e.Key != buildKey(dir, fpm) || time.Now().After(e.Until) {
		return BrokenPHP{}, false
	}
	return e.B, true
}

func rememberBroken(dir, fpm string, b BrokenPHP) {
	f := brokenFile()
	if f == "" {
		return
	}
	m := readBroken()
	m[dir] = brokenEntry{Key: buildKey(dir, fpm), Until: time.Now().Add(time.Hour), B: b}
	if out, err := json.Marshal(m); err == nil {
		_ = os.MkdirAll(filepath.Dir(f), 0o700)
		_ = os.WriteFile(f, out, 0o600)
	}
}

// ForgetBroken drops the remembered crashes, so the next look tries every build again (after a repair).
func ForgetBroken() {
	if f := brokenFile(); f != "" {
		_ = os.Remove(f)
	}
	phpOnce.Lock()
	phpCache, phpSig = nil, ""
	phpOnce.Unlock()
}

// phpSignature names every PHP build and its modification time: cheap stat calls only.
func phpSignature() string {
	var b strings.Builder
	for _, build := range phpBuilds() {
		real, _ := filepath.EvalSymlinks(build.dir)
		b.WriteString(real)
		if st, err := os.Stat(build.fpm); err == nil {
			b.WriteString(st.ModTime().String())
		}
		b.WriteByte(0)
	}
	return b.String()
}

type phpBuild struct{ dir, fpm, cli string }

// phpBuilds lists where PHP may be installed. Windows has no PHP-FPM: php-cgi answers requests there.
func phpBuilds() (out []phpBuild) {
	if goruntime.GOOS == "windows" {
		for _, dir := range programs.Find("php") {
			out = append(out, phpBuild{dir, filepath.Join(dir, "php-cgi.exe"), filepath.Join(dir, "php.exe")})
		}
		return out
	}
	for _, prefix := range brewPrefixes {
		dirs, _ := filepath.Glob(filepath.Join(prefix, "opt", "php@*"))
		for _, dir := range append(dirs, filepath.Join(prefix, "opt", "php")) {
			out = append(out, phpBuild{dir, filepath.Join(dir, "sbin", "php-fpm"), filepath.Join(dir, "bin", "php")})
		}
	}
	return out
}

// FindPHP returns the installed version "X.Y".
func FindPHP(v string) (PHP, bool) {
	for _, p := range PHPVersions() {
		if p.Version == v {
			return p, true
		}
	}
	return PHP{}, false
}

// Closest returns the installed version matching X.Y of full, else the next newer one.
func ClosestPHP(full string) string {
	parts := strings.SplitN(full, ".", 3)
	if len(parts) < 2 {
		return ""
	}
	want := parts[0] + "." + parts[1]
	for _, p := range PHPVersions() {
		if p.Version == want || versionLess(want, p.Version) {
			return p.Version
		}
	}
	return ""
}

// Apache returns the httpd binary and its module dir.
func Apache() (bin, modules, mimeTypes string, ok bool) {
	if goruntime.GOOS == "windows" {
		for _, dir := range programs.Find("apache") {
			if bin = filepath.Join(dir, "bin", "httpd.exe"); isExec(bin) {
				return bin, filepath.Join(dir, "modules"), filepath.Join(dir, "conf", "mime.types"), true
			}
		}
		return "", "", "", false
	}
	for _, prefix := range brewPrefixes {
		bin = filepath.Join(prefix, "opt", "httpd", "bin", "httpd")
		if isExec(bin) {
			return bin, filepath.Join(prefix, "opt", "httpd", "lib", "httpd", "modules"), filepath.Join(prefix, "etc", "httpd", "mime.types"), true
		}
	}
	return "", "", "", false
}

// MySQL returns the base dir of MySQL 8.4 LTS.
// Nginx finds nginx and its mime.types and fastcgi_params (Homebrew).
func Nginx() (bin, mime, fastcgi string, ok bool) {
	for _, prefix := range brewPrefixes {
		bin = filepath.Join(prefix, "opt", "nginx", "bin", "nginx")
		if !isExec(bin) {
			bin = filepath.Join(prefix, "bin", "nginx")
		}
		etc := filepath.Join(prefix, "etc", "nginx")
		if isExec(bin) {
			return bin, filepath.Join(etc, "mime.types"), filepath.Join(etc, "fastcgi_params"), true
		}
	}
	return "", "", "", false
}

func MySQL() (base string, ok bool) {
	if goruntime.GOOS == "windows" {
		for _, base = range programs.Find("mysql") {
			if isExec(filepath.Join(base, "bin", "mysqld.exe")) {
				return base, true
			}
		}
		return "", false
	}
	for _, prefix := range brewPrefixes {
		base = filepath.Join(prefix, "opt", "mysql@8.4")
		if isExec(filepath.Join(base, "bin", "mysqld")) {
			return base, true
		}
	}
	return "", false
}

// Valet returns the valet binary if Laravel Valet is installed.
func Valet() (string, bool) {
	for _, prefix := range brewPrefixes {
		b := filepath.Join(prefix, "bin", "valet")
		if isExec(b) {
			return b, true
		}
	}
	return "", false
}

func isExec(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir() && (st.Mode()&0o111 != 0 || goruntime.GOOS == "windows") // Windows has no such mode
}

func run(name string, args ...string) string {
	out, _ := exec.Command(name, args...).Output()
	return strings.TrimSpace(string(out))
}

// runCombined returns stdout and stderr separately (both trimmed of surrounding space).
func runCombined(name string, args ...string) (string, string) {
	cmd := exec.Command(name, args...)
	var o, e strings.Builder
	cmd.Stdout, cmd.Stderr = &o, &e
	_ = cmd.Run()
	return strings.TrimSpace(o.String()), strings.TrimSpace(e.String())
}

func runStderr(name string, args ...string) string {
	cmd := exec.Command(name, args...)
	var b strings.Builder
	cmd.Stderr = &b
	_ = cmd.Run()
	return b.String()
}

func versionLess(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		if pa[i] != pb[i] {
			return atoi(pa[i]) < atoi(pb[i])
		}
	}
	return len(pa) < len(pb)
}

func atoi(s string) int {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			break
		}
		n = n*10 + int(r-'0')
	}
	return n
}
