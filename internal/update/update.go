// Package update finds, verifies and installs new versions of the LocalSites app.
//
// Each release carries a signed manifest (update.json and update.json.sig, ed25519). Nothing is installed
// unless the manifest's signature matches the public key built into the app, the download matches the
// size and SHA-256 in that manifest, and the new app reports the expected version when run. Checking
// only reads the public release list; nothing about this Mac is sent.
//
// The swap itself is done by a short-lived helper (Apply) after the app and the background service have
// quit: the running app moves to updates/previous (kept for switching back) and the new one takes its place.
package update

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/localsites/localsites/internal/codesign"
	"github.com/localsites/localsites/internal/secrets"
	"github.com/localsites/localsites/internal/version"
)

// BundleID is the app's CFBundleIdentifier; an update must have the same one.
const BundleID = "com.wails.localsites"

// AppName is the bundle folder name.
const AppName = "LocalSites.app"

// FeedURL lists releases (GitHub's format). Tests point it at a local server.
var FeedURL = "https://api.github.com/repos/" + version.Repo + "/releases?per_page=20"

// AllowHTTP lets tests download from this Mac (127.0.0.1) over http. Everything else must use https.
var AllowHTTP = false

func init() {
	// tests point the release list at a local server; manifests must still carry the built-in key's signature
	if f := os.Getenv("LOCALSITES_UPDATE_FEED"); f != "" {
		FeedURL, AllowHTTP = f, true
	}
}

// File is one download in a manifest.
type File struct {
	Name string `json:"name"`
	OS   string `json:"os"`
	Arch string `json:"arch"` // amd64, arm64 or universal
	// Format: "" (a zipped macOS app), "deb" or "rpm" (Linux packages)
	Format string `json:"format,omitempty"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Manifest describes a release. Its exact bytes are signed.
type Manifest struct {
	Version  string   `json:"version"`
	Date     string   `json:"date"`
	Channel  string   `json:"channel"` // stable or beta
	Title    string   `json:"title"`
	Notes    []string `json:"notes"`
	Security bool     `json:"security,omitempty"` // contains a security fix
	Files    []File   `json:"files"`
}

// Phase is where an update is.
type Phase string

const (
	Idle        Phase = "idle"        // up to date, or never checked
	Checking    Phase = "checking"    // asking for the release list
	Available   Phase = "available"   // a newer, correctly signed release exists
	Downloading Phase = "downloading" // in the background
	Ready       Phase = "ready"       // downloaded, verified and unpacked; installs on restart or quit
	Installing  Phase = "installing"  // the helper is swapping the app
	Failed      Phase = "error"
)

// Status is what the app shows.
type Status struct {
	Current    string    `json:"current"`
	Phase      Phase     `json:"phase"`
	Latest     *Manifest `json:"latest,omitempty"`
	Size       int64     `json:"size,omitempty"` // download size for this Mac
	ReleaseURL string    `json:"release_url,omitempty"`
	Message    string    `json:"message,omitempty"`
	Error      string    `json:"error,omitempty"`
	Done       int64     `json:"done,omitempty"` // bytes downloaded
	LastCheck  time.Time `json:"last_check,omitzero"`
	Kept       string    `json:"kept,omitempty"` // version kept in updates/previous, for switching back
	Signed     bool      `json:"signed"`         // this build has an update key (otherwise it can only point to the release page)
	Supported  bool      `json:"supported"`      // in-app install works on this system
	Result     string    `json:"result,omitempty"`
}

// Updater keeps the state of one update at a time.
type Updater struct {
	Dir     string // where downloads, the kept version and state live
	Current string

	mu     sync.Mutex
	st     Status
	file   File // download for this Mac
	assets map[string]string
	notes  []byte // signed manifest bytes of st.Latest
	sig    []byte
	busy   bool
}

type saved struct {
	LastCheck time.Time `json:"last_check"`
}

// New loads the saved state from dir.
func New(dir string) *Updater {
	// versions up to 1.10.0 kept it as LocalSites.app
	_ = os.Rename(filepath.Join(dir, "previous", AppName), filepath.Join(dir, "previous", keptName))
	u := &Updater{Dir: dir, Current: version.Version}
	u.st = Status{Current: u.Current, Phase: Idle, Signed: PublicKey != "", Supported: runtime.GOOS == "darwin" || installedFormat() != ""}
	var s saved
	if b, err := os.ReadFile(filepath.Join(dir, "state.json")); err == nil && json.Unmarshal(b, &s) == nil {
		u.st.LastCheck = s.LastCheck
	}
	u.st.Kept = keptVersion(dir)
	if b, err := os.ReadFile(filepath.Join(dir, "result.json")); err == nil {
		var r Result
		if json.Unmarshal(b, &r) == nil {
			switch {
			case r.Error != "":
				u.st.Result = "The last update didn't install: " + r.Error
			case r.From != "" && r.To != "":
				u.st.Result = "Updated from " + r.From + " to " + r.To + "."
				if Less(r.To, r.From) {
					u.st.Result = "Switched back from " + r.From + " to " + r.To + "."
				}
			}
		}
		_ = os.Remove(filepath.Join(dir, "result.json"))
	}
	// a download from before a restart is still usable: Download checks it again
	return u
}

// keptName is the folder of the version kept for switching back. It doesn't end in .app, so macOS (the Dock,
// Spotlight, Open With) never opens it by mistake and runs an old service. The signature doesn't depend on it.
const keptName = "LocalSites.kept"

func keptVersion(dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, "previous", "version.txt"))
	if err != nil {
		return ""
	}
	if _, err := os.Stat(filepath.Join(dir, "previous", keptName)); err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// Status returns a copy of the current state.
func (u *Updater) Status() Status {
	u.mu.Lock()
	defer u.mu.Unlock()
	s := u.st
	return s
}

func (u *Updater) set(f func(*Status)) {
	u.mu.Lock()
	f(&u.st)
	u.mu.Unlock()
}

type ghRelease struct {
	Tag        string `json:"tag_name"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
	HTMLURL    string `json:"html_url"`
	Assets     []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
	} `json:"assets"`
}

var client = &http.Client{Timeout: 30 * time.Second}

func get(u string, limit int64) ([]byte, error) {
	if err := checkURL(u); err != nil {
		return nil, err
	}
	req, _ := http.NewRequest("GET", u, nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "LocalSites/"+version.Version)
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, &httpError{res.StatusCode, res.Status}
	}
	return io.ReadAll(io.LimitReader(res.Body, limit))
}

type httpError struct {
	code   int
	status string
}

func (h *httpError) Error() string { return "the server answered " + h.status }

func checkURL(raw string) error {
	p, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if p.Scheme == "https" || (AllowHTTP && p.Scheme == "http" && (p.Hostname() == "127.0.0.1" || p.Hostname() == "localhost")) {
		return nil
	}
	return fmt.Errorf("refusing to download over %s", p.Scheme)
}

// Check looks for the newest correctly signed release on the channel (stable or beta).
func (u *Updater) Check(channel string) Status {
	u.mu.Lock()
	if u.busy || u.st.Phase == Installing {
		s := u.st
		u.mu.Unlock()
		return s
	}
	prev := u.st.Phase
	u.st.Phase, u.st.Error, u.st.Message = Checking, "", ""
	u.mu.Unlock()

	m, raw, sig, rel, assets, err := u.newest(channel)
	now := time.Now()
	u.saveState(now)
	u.mu.Lock()
	defer u.mu.Unlock()
	u.st.LastCheck = now
	switch {
	case err != nil:
		u.st.Phase, u.st.Error = Failed, err.Error()
		if prev == Ready { // a failed check doesn't throw away a finished download
			u.st.Phase = Ready
		}
	case m == nil:
		u.st.Phase, u.st.Latest, u.st.Message = Idle, nil, "You're up to date."
	case prev == Ready && u.st.Latest != nil && u.st.Latest.Version == m.Version:
		u.st.Phase = Ready
	default:
		f, ok := pick(m.Files)
		u.st.Latest, u.st.ReleaseURL, u.notes, u.sig, u.assets = m, rel, raw, sig, assets
		u.st.Phase, u.st.Message = Available, "LocalSites "+m.Version+" is available."
		u.file, u.st.Size = f, f.Size
		if !ok {
			u.st.Message = "LocalSites " + m.Version + " is available, but not yet for this Mac (" + runtime.GOOS + "/" + runtime.GOARCH + ")."
		}
		if u.ready(m.Version) {
			u.st.Phase = Ready
		}
	}
	return u.st
}

func (u *Updater) saveState(t time.Time) {
	_ = os.MkdirAll(u.Dir, 0o700)
	b, _ := json.Marshal(saved{LastCheck: t})
	_ = os.WriteFile(filepath.Join(u.Dir, "state.json"), b, 0o600)
}

// newest returns the highest release above the current version whose manifest is correctly signed.
// Releases with a missing or bad signature are skipped, never trusted.
func (u *Updater) newest(channel string) (*Manifest, []byte, []byte, string, map[string]string, error) {
	body, err := get(FeedURL, 4<<20)
	var he *httpError
	if errors.As(err, &he) && he.code == 404 {
		return nil, nil, nil, "", nil, errors.New("no public releases yet")
	}
	if err != nil {
		return nil, nil, nil, "", nil, fmt.Errorf("couldn't reach the release list (%v)", err)
	}
	var rels []ghRelease
	if err := json.Unmarshal(body, &rels); err != nil {
		return nil, nil, nil, "", nil, errors.New("the release list isn't readable")
	}
	var best *Manifest
	var bestRaw, bestSig []byte
	var bestURL string
	var bestAssets map[string]string
	var lastErr error
	for _, r := range rels {
		if r.Draft || (r.Prerelease && channel != "beta") {
			continue
		}
		v := strings.TrimPrefix(r.Tag, "v")
		if !Less(u.Current, v) || (best != nil && !Less(best.Version, v)) {
			continue
		}
		assets := map[string]string{}
		for _, a := range r.Assets {
			assets[a.Name] = a.URL
		}
		if assets["update.json"] == "" || assets["update.json.sig"] == "" {
			continue // a release without a signed manifest can't be installed from the app
		}
		raw, err := get(assets["update.json"], 1<<20)
		if err != nil {
			lastErr = err
			continue
		}
		sig, err := get(assets["update.json.sig"], 4096)
		if err != nil {
			lastErr = err
			continue
		}
		m, err := Verify(raw, sig)
		if err != nil {
			lastErr = fmt.Errorf("release %s: %v", v, err)
			continue
		}
		if m.Version != v {
			lastErr = fmt.Errorf("release %s: its manifest says %s", v, m.Version)
			continue
		}
		if m.Channel == "beta" && channel != "beta" { // signed as a beta: never offered as stable, whatever GitHub says
			continue
		}
		best, bestRaw, bestSig, bestURL, bestAssets = m, raw, sig, r.HTMLURL, assets
	}
	if best == nil && lastErr != nil {
		return nil, nil, nil, "", nil, lastErr
	}
	return best, bestRaw, bestSig, bestURL, bestAssets, nil
}

// Verify checks a manifest's signature with the built-in public key and parses it.
func Verify(raw, sig []byte) (*Manifest, error) {
	if PublicKey == "" {
		return nil, errors.New("this build has no update key")
	}
	pub, err := base64.StdEncoding.DecodeString(PublicKey)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return nil, errors.New("the built-in update key is damaged")
	}
	s, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sig)))
	if err != nil || !ed25519.Verify(pub, raw, s) {
		return nil, errors.New("the signature doesn't match LocalSites' key, so it was ignored")
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, errors.New("the manifest isn't readable")
	}
	if m.Version == "" || len(m.Files) == 0 {
		return nil, errors.New("the manifest is incomplete")
	}
	return &m, nil
}

// Sign signs manifest bytes (used by the release tool).
func Sign(priv ed25519.PrivateKey, raw []byte) []byte {
	return []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, raw)) + "\n")
}

func pick(files []File) (File, bool) {
	return pickFor(files, runtime.GOOS, runtime.GOARCH, installedFormat())
}

// pickFor chooses the download for a system: on Linux, the package of the kind LocalSites was installed with.
func pickFor(files []File, goos, goarch, format string) (File, bool) {
	ok := func(f File) bool { return f.OS == goos && (goos != "linux" || (format != "" && f.Format == format)) }
	for _, f := range files {
		if ok(f) && f.Arch == goarch {
			return f, true
		}
	}
	for _, f := range files {
		if ok(f) && f.Arch == "universal" {
			return f, true
		}
	}
	return File{}, false
}

func (u *Updater) verDir(v string) string { return filepath.Join(u.Dir, "v"+v) }

// ready reports whether version v is downloaded, verified and unpacked (call with u.mu held).
func (u *Updater) ready(v string) bool {
	_, err := os.Stat(filepath.Join(u.verDir(v), "ok"))
	return err == nil
}

// DownloadNewest checks again before it downloads: the offer on screen can be a day old, and downloading it
// would only lead to a second update. When the check gets no answer, the version already found is used.
func (u *Updater) DownloadNewest(channel string, done func(Status)) (Status, error) {
	if p := u.Status().Phase; p == Available || p == Failed {
		u.Check(channel)
	}
	return u.Download(done)
}

// Download fetches and unpacks the available update in the background. done is called when it finishes.
func (u *Updater) Download(done func(Status)) (Status, error) {
	u.mu.Lock()
	if u.st.Latest == nil || (u.st.Phase != Available && u.st.Phase != Failed) {
		s := u.st
		u.mu.Unlock()
		if s.Phase == Ready || s.Phase == Downloading {
			return s, nil
		}
		return s, errors.New("there's no update to download. Check for updates first")
	}
	if u.file.Name == "" {
		u.mu.Unlock()
		return u.Status(), errors.New("this release has no download for this Mac")
	}
	if !u.st.Supported {
		u.mu.Unlock()
		return u.Status(), errors.New("installing from the app works on macOS only for now. Download it from the release page")
	}
	m, f, link, raw, sig := u.st.Latest, u.file, u.assets[u.file.Name], u.notes, u.sig
	u.busy = true
	u.st.Phase, u.st.Done, u.st.Error = Downloading, 0, ""
	s := u.st
	u.mu.Unlock()
	go func() {
		err := u.fetch(m, f, link, raw, sig)
		u.mu.Lock()
		u.busy = false
		if err != nil {
			u.st.Phase, u.st.Error = Failed, err.Error()
		} else {
			u.st.Phase, u.st.Done, u.st.Message = Ready, f.Size, "LocalSites "+m.Version+" is ready to install."
		}
		st := u.st
		u.mu.Unlock()
		if done != nil {
			done(st)
		}
	}()
	return s, nil
}

func (u *Updater) fetch(m *Manifest, f File, link string, raw, sig []byte) error {
	if link == "" {
		return errors.New("the release has no " + f.Name)
	}
	if err := checkURL(link); err != nil {
		return err
	}
	dir := u.verDir(m.Version)
	_ = os.RemoveAll(dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	zip := filepath.Join(dir, "update.zip")
	if f.Format != "" { // a Linux package: kept as it is, installed by the package manager
		zip = filepath.Join(dir, "update."+f.Format)
	}
	if err := u.download(link, zip, f); err != nil {
		_ = os.RemoveAll(dir)
		return err
	}
	_ = os.WriteFile(filepath.Join(dir, "update.json"), raw, 0o600)
	_ = os.WriteFile(filepath.Join(dir, "update.json.sig"), sig, 0o600)
	if f.Format != "" {
		return os.WriteFile(filepath.Join(dir, "ok"), []byte(m.Version), 0o600)
	}
	if err := unpack(zip, filepath.Join(dir, "app"), m.Version); err != nil {
		_ = os.RemoveAll(dir)
		return err
	}
	return os.WriteFile(filepath.Join(dir, "ok"), []byte(m.Version), 0o600)
}

func (u *Updater) download(link, dst string, f File) error {
	req, _ := http.NewRequest("GET", link, nil)
	req.Header.Set("User-Agent", "LocalSites/"+version.Version)
	c := &http.Client{Timeout: 30 * time.Minute}
	res, err := c.Do(req)
	if err != nil {
		return fmt.Errorf("download failed: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("download failed: %s", res.Status)
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	h := sha256.New()
	w := &progress{u: u}
	n, err := io.Copy(io.MultiWriter(out, h, w), io.LimitReader(res.Body, f.Size+1))
	if err != nil {
		return fmt.Errorf("download failed: %v", err)
	}
	if n != f.Size {
		return fmt.Errorf("the download is %d bytes, the signed manifest says %d; it was deleted", n, f.Size)
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, f.SHA256) {
		return errors.New("the download doesn't match the signed checksum; it was deleted")
	}
	return out.Close()
}

type progress struct{ u *Updater }

func (p *progress) Write(b []byte) (int, error) {
	p.u.set(func(s *Status) { s.Done += int64(len(b)) })
	return len(b), nil
}

// unpack extracts the zip with ditto (keeps code signatures and permissions) and checks the app inside.
func unpack(zip, dst, want string) error {
	_ = os.RemoveAll(dst)
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return err
	}
	if out, err := exec.Command("/usr/bin/ditto", "-x", "-k", zip, dst).CombinedOutput(); err != nil {
		return fmt.Errorf("couldn't unpack the update: %s", strings.TrimSpace(string(out)))
	}
	ents, _ := os.ReadDir(dst)
	if len(ents) != 1 || ents[0].Name() != AppName {
		return errors.New("the update doesn't contain " + AppName)
	}
	return CheckBundle(filepath.Join(dst, AppName), want)
}

// CheckBundle makes sure path is a LocalSites app of version want (any version if want is "")
// that runs on this Mac.
func CheckBundle(app, want string) error {
	read := func(key string) string { return plistValue(app, key) }
	if id := read("CFBundleIdentifier"); id != BundleID {
		return fmt.Errorf("%s is not LocalSites (bundle id %q)", filepath.Base(app), id)
	}
	if want != "" {
		if v := read("CFBundleShortVersionString"); v != want {
			return fmt.Errorf("the app inside says version %q, expected %s", v, want)
		}
	}
	bin := filepath.Join(app, "Contents", "MacOS", "LocalSites")
	cmd := exec.Command(bin, "update-selftest")
	cmd.Env = append(os.Environ(), "LOCALSITES_SELFTEST=1")
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("the new app doesn't run on this Mac: %v", err)
	}
	if want != "" && strings.TrimSpace(string(out)) != want {
		return fmt.Errorf("the new app reports version %q, expected %s", strings.TrimSpace(string(out)), want)
	}
	unlist(app) // running it registered this copy with macOS
	return nil
}

func plistValue(app, key string) string {
	out, _ := exec.Command("/usr/bin/plutil", "-extract", key, "raw", "-o", "-", filepath.Join(app, "Contents", "Info.plist")).Output()
	return strings.TrimSpace(string(out))
}

const lsregister = "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"

// unlist keeps a copy of the app that LocalSites keeps for itself (downloads, the version kept for
// switching back) out of Launchpad, the Apps list and "Open with", so only the installed app shows.
func unlist(app string) {
	if _, err := os.Stat(lsregister); err == nil {
		_ = exec.Command(lsregister, "-u", app).Run()
	}
	// Spotlight (which the Apps list uses) skips folders holding this file
	_ = os.WriteFile(filepath.Join(filepath.Dir(app), ".metadata_never_index"), nil, 0o600)
}

// BundleOf turns the app's executable path into its .app folder.
func BundleOf(exe string) (string, error) {
	exe = filepath.Clean(exe)
	app := filepath.Dir(filepath.Dir(filepath.Dir(exe)))
	if filepath.Base(exe) != "LocalSites" || filepath.Base(filepath.Dir(exe)) != "MacOS" || !strings.HasSuffix(app, ".app") {
		return "", errors.New("LocalSites isn't running from its app here (perhaps the command-line tool). Update it the way you installed it")
	}
	if err := CheckBundle(app, ""); err != nil {
		return "", err
	}
	if err := writable(filepath.Dir(app)); err != nil {
		return "", fmt.Errorf("can't replace the app in %s: %v. Move LocalSites to Applications or your home folder", filepath.Dir(app), err)
	}
	return app, nil
}

func writable(dir string) error {
	f, err := os.CreateTemp(dir, ".localsites-write-test-*")
	if err != nil {
		return errors.New("no permission to write there")
	}
	f.Close()
	return os.Remove(f.Name())
}

// Plan is what the helper does.
type Plan struct {
	From       string `json:"from"`        // the app to put in place
	To         string `json:"to"`          // where the running app is
	FromVer    string `json:"from_ver"`    // version of From
	ToVer      string `json:"to_ver"`      // version currently at To (kept for switching back)
	Wait       []int  `json:"wait"`        // processes that must quit first (the app, the service)
	Then       string `json:"then"`        // "open" (start the app), "open-bg" (start it without focus), "service" (start only the service), ""
	Dir        string `json:"dir"`         // the updates folder
	ConfigFrom string `json:"config_from"` // config backup made before the swap

	// The next three only count when they arrive over the helper's stdin pipe from the process that started
	// it (the signed service); a plan file alone never turns the key handover on.
	Handover bool   `json:"handover,omitempty"`  // the new app gets the vault key from the helper
	Rollback bool   `json:"rollback,omitempty"`  // From is the kept previous version
	WantHash string `json:"want_hash,omitempty"` // rollback: the code hash recorded when From was moved aside

	StagedHash string `json:"-"` // set by the helper: code hash of the staged app it checked
}

// Result is what the helper leaves for the next start.
type Result struct {
	From  string    `json:"from"`
	To    string    `json:"to"`
	Error string    `json:"error,omitempty"`
	At    time.Time `json:"at"`
}

// Prepare stages an install of the downloaded version (or a switch back to the kept one) and returns the
// plan the helper runs. It checks the staged app again right before use.
func (u *Updater) Prepare(target string, rollback bool) (Plan, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.st.Phase == Installing {
		return Plan{}, errors.New("an update is already being installed")
	}
	if !u.st.Supported {
		return Plan{}, errors.New("installing from the app works on macOS only for now")
	}
	inc := filepath.Join(u.Dir, "incoming")
	_ = os.RemoveAll(inc)
	if err := os.MkdirAll(inc, 0o700); err != nil {
		return Plan{}, err
	}
	p := Plan{To: target, ToVer: u.Current, Dir: u.Dir}
	if rollback {
		kept := keptVersion(u.Dir)
		if kept == "" {
			return Plan{}, errors.New("no other version is kept")
		}
		if err := CheckBundle(filepath.Join(u.Dir, "previous", keptName), kept); err != nil {
			return Plan{}, err
		}
		if secrets.VaultInUse() {
			// the kept app must still be the build recorded when it was put aside
			if rec, err := os.ReadFile(filepath.Join(u.Dir, "previous", "cdhash.txt")); err == nil {
				p.WantHash = strings.TrimSpace(string(rec))
				if info, err := codesign.Bundle(filepath.Join(u.Dir, "previous", keptName)); err != nil || info.CDHash != p.WantHash {
					return Plan{}, errors.New("the kept version was changed since it was put aside; install the release again")
				}
			}
		}
		if err := move(filepath.Join(u.Dir, "previous", keptName), filepath.Join(inc, AppName)); err != nil {
			return Plan{}, err
		}
		p.FromVer = kept
	} else {
		if u.st.Latest == nil || !u.ready(u.st.Latest.Version) {
			return Plan{}, errors.New("the update isn't downloaded yet")
		}
		v := u.st.Latest.Version
		dir := u.verDir(v)
		// check the saved files again: signature, checksum, then unpack afresh
		raw, _ := os.ReadFile(filepath.Join(dir, "update.json"))
		sig, _ := os.ReadFile(filepath.Join(dir, "update.json.sig"))
		m, err := Verify(raw, sig)
		if err != nil || m.Version != v {
			return Plan{}, errors.New("the downloaded update no longer matches its signature; download it again")
		}
		f, ok := pick(m.Files)
		if !ok || hashFile(filepath.Join(dir, "update.zip")) != strings.ToLower(f.SHA256) {
			return Plan{}, errors.New("the downloaded update was changed on disk; download it again")
		}
		if err := unpack(filepath.Join(dir, "update.zip"), inc, v); err != nil {
			return Plan{}, err
		}
		p.FromVer = v
	}
	p.From = filepath.Join(inc, AppName)
	u.st.Phase = Installing
	return p, nil
}

// Cancel returns to the state before Prepare when the helper couldn't be started.
func (u *Updater) Cancel(p Plan, rollback bool) {
	if rollback {
		_ = move(p.From, filepath.Join(u.Dir, "previous", keptName))
	}
	u.set(func(s *Status) {
		s.Phase = Idle
		if s.Latest != nil && u.ready(s.Latest.Version) {
			s.Phase = Ready
		}
	})
}

func hashFile(p string) string {
	f, err := os.Open(p)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Spawn starts the helper (exe update-apply <plan file>) in its own session, so it outlives the service.
// The plan file holds the steps; the key handover switches (Handover, Rollback, WantHash) go to the helper
// only over its stdin, so a file left on disk can't turn the handover on.
func Spawn(exe string, p Plan) error {
	full, _ := json.Marshal(p)
	fp := p
	fp.Handover, fp.Rollback, fp.WantHash = false, false, ""
	b, _ := json.Marshal(fp)
	pf := filepath.Join(p.Dir, "plan.json")
	if err := os.WriteFile(pf, b, 0o600); err != nil {
		return err
	}
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer r.Close()
	_, err = w.Write(full) // small: fits the pipe, so no reader is needed yet
	w.Close()
	if err != nil {
		return err
	}
	logf, _ := os.OpenFile(filepath.Join(p.Dir, "update.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	cmd := exec.Command(exe, "update-apply", pf)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = r, logf, logf
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// pipePlan reads the plan the parent sent over stdin; ok is false when stdin isn't a pipe (a file, a
// terminal, nothing) or holds no plan.
func pipePlan(f *os.File) (p Plan, ok bool) {
	if st, err := f.Stat(); err != nil || st.Mode()&os.ModeNamedPipe == 0 {
		return p, false
	}
	_ = f.SetReadDeadline(time.Now().Add(5 * time.Second))
	b, err := io.ReadAll(io.LimitReader(f, 1<<20))
	return p, err == nil && json.Unmarshal(b, &p) == nil
}

// Apply runs in the helper: wait for the app and service to quit, keep the running app in
// updates/previous, put the new one in its place, and undo everything if a step fails.
func Apply(planFile string) (Plan, error) {
	var p Plan
	b, err := os.ReadFile(planFile)
	if err != nil {
		return p, err
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return p, err
	}
	_ = os.Remove(planFile)
	if pp, ok := pipePlan(os.Stdin); ok && pp.From == p.From && pp.To == p.To {
		p.Handover, p.Rollback, p.WantHash = pp.Handover, pp.Rollback, pp.WantHash
	}
	res := Result{From: p.ToVer, To: p.FromVer, At: time.Now()}
	err = apply(&p)
	if err != nil {
		res.Error = err.Error()
	}
	rb, _ := json.Marshal(res)
	_ = os.WriteFile(filepath.Join(p.Dir, "result.json"), rb, 0o600)
	return p, err
}

// checkStaged decides whether the vault key may go to the staged app: it must be signed like this one
// and not older (a downgrade only through a rollback of the kept version, which must be the recorded build).
func checkStaged(info codesign.Info, ownVer, stagedVer string, p Plan) error {
	switch {
	case !info.MatchesUs:
		return errors.New("the new app isn't signed like this one")
	case p.Rollback && (p.WantHash == "" || info.CDHash != p.WantHash):
		return errors.New("the kept version isn't the build that was put aside")
	case !p.Rollback && Less(stagedVer, ownVer):
		return fmt.Errorf("the new app (%s) is older than this one (%s)", stagedVer, ownVer)
	}
	return nil
}

func apply(p *Plan) error {
	if !strings.HasSuffix(p.To, ".app") || !strings.HasSuffix(p.From, ".app") {
		return errors.New("bad paths")
	}
	deadline := time.Now().Add(90 * time.Second)
	for _, pid := range p.Wait {
		for pid > 0 && alive(pid) {
			if time.Now().After(deadline) {
				return fmt.Errorf("LocalSites (process %d) didn't quit, so nothing was changed", pid)
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	oldHash := ""
	if p.Handover && secrets.VaultInUse() {
		info, err := codesign.Bundle(p.From)
		if err == nil {
			err = checkStaged(info, version.Version, plistValue(p.From, "CFBundleShortVersionString"), *p)
		}
		if err != nil {
			return fmt.Errorf("the saved passwords' key can't be handed to the new app, so nothing was changed: %v", err)
		}
		p.StagedHash = info.CDHash
		if oi, err := codesign.Bundle(p.To); err == nil {
			oldHash = oi.CDHash
		}
	}
	keep := filepath.Join(p.Dir, "previous")
	old := filepath.Join(keep, keptName)
	_ = os.RemoveAll(keep)
	if err := os.MkdirAll(keep, 0o700); err != nil {
		return err
	}
	if err := move(p.To, old); err != nil {
		return fmt.Errorf("couldn't move the current app aside: %v", err)
	}
	if err := move(p.From, p.To); err != nil {
		if rerr := move(old, p.To); rerr != nil {
			return fmt.Errorf("couldn't put the new app in place (%v) nor restore the old one (%v); it is in %s", err, rerr, old)
		}
		return fmt.Errorf("couldn't put the new app in place: %v; the old one was restored", err)
	}
	_ = os.WriteFile(filepath.Join(keep, "version.txt"), []byte(p.ToVer+"\n"), 0o600)
	if oldHash != "" {
		_ = os.WriteFile(filepath.Join(keep, "cdhash.txt"), []byte(oldHash+"\n"), 0o600)
	}
	unlist(old)
	_ = os.RemoveAll(filepath.Dir(p.From))
	// downloads of versions now installed or older are no longer needed
	ents, _ := os.ReadDir(p.Dir)
	for _, e := range ents {
		if v, ok := strings.CutPrefix(e.Name(), "v"); ok && e.IsDir() && !Less(p.FromVer, v) {
			_ = os.RemoveAll(filepath.Join(p.Dir, e.Name()))
		}
	}
	return nil
}

// move renames, or copies with ditto when the folders are on different volumes.
func move(from, to string) error {
	if err := os.Rename(from, to); err == nil {
		return nil
	} else if !errors.Is(err, syscall.EXDEV) {
		return err
	}
	if out, err := exec.Command("/usr/bin/ditto", from, to).CombinedOutput(); err != nil {
		_ = os.RemoveAll(to)
		return errors.New(strings.TrimSpace(string(bytes.TrimSpace(out))))
	}
	return os.RemoveAll(from)
}

// Less compares dotted versions numerically (0.9.0 < 0.10.0); a pre-release suffix ("-beta.1") sorts first.
func Less(a, b string) bool {
	ca, pa := splitPre(a)
	cb, pb := splitPre(b)
	x, y := strings.Split(ca, "."), strings.Split(cb, ".")
	for i := 0; i < len(x) || i < len(y); i++ {
		var m, n int
		if i < len(x) {
			m, _ = strconv.Atoi(x[i])
		}
		if i < len(y) {
			n, _ = strconv.Atoi(y[i])
		}
		if m != n {
			return m < n
		}
	}
	switch {
	case pa == pb:
		return false
	case pa == "":
		return false
	case pb == "":
		return true
	}
	return preLess(pa, pb)
}

// preLess compares pre-release identifiers semver-style: numbers numerically, and a number before text
// (beta.9 < beta.10).
func preLess(a, b string) bool {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(x) && i < len(y); i++ {
		m, merr := strconv.Atoi(x[i])
		n, nerr := strconv.Atoi(y[i])
		switch {
		case merr == nil && nerr == nil && m != n:
			return m < n
		case merr == nil && nerr != nil:
			return true
		case merr != nil && nerr == nil:
			return false
		case merr != nil && nerr != nil && x[i] != y[i]:
			return x[i] < y[i]
		}
	}
	return len(x) < len(y)
}

func splitPre(v string) (string, string) {
	c, p, _ := strings.Cut(strings.TrimPrefix(v, "v"), "-")
	return c, p
}
