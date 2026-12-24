package engine

import (
	"errors"
	"fmt"
	"github.com/localsites/localsites/internal/notices"
	"os"
	"path/filepath"
	goruntime "runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/localsites/localsites/internal/config"
	"github.com/localsites/localsites/internal/secrets"
	"github.com/localsites/localsites/internal/update"
)

// UpdateStatus is the update state plus the person's choices about it.
type UpdateStatus struct {
	update.Status
	Skipped bool `json:"skipped,omitempty"`
	OnQuit  bool `json:"on_quit,omitempty"` // a ready update installs when LocalSites quits
}

var updNotified sync.Map // version → already told the person

func (e *Engine) updater() *update.Updater {
	e.updOnce.Do(func() { e.upd = update.New(filepath.Join(e.P.Data, "updates")) })
	return e.upd
}

func (e *Engine) updChannel() string {
	if c := e.Store.Get().Settings.UpdateChannel; c != "" {
		return c
	}
	return "stable"
}

// UpdateState returns where an update is.
func (e *Engine) UpdateState() UpdateStatus {
	st := e.updater().Status()
	return updateStatus(st, e.Store.Get().Settings)
}

// updateStatus adds the person's choices to the updater's state: whether they skipped this version, and
// whether a ready update installs when LocalSites quits (their update mode, or "when I quit" for this version).
func updateStatus(st update.Status, s config.Settings) UpdateStatus {
	out := UpdateStatus{Status: st}
	if st.Latest != nil {
		out.Skipped = s.UpdateSkip == st.Latest.Version
		out.OnQuit = !out.Skipped && (s.UpdateMode == "download" || s.UpdateMode == "auto" || s.UpdateLater == st.Latest.Version)
	}
	return out
}

// CheckUpdate asks for the newest release now (always allowed, even with automatic checks off).
func (e *Engine) CheckUpdate() UpdateStatus {
	e.updater().Check(e.updChannel())
	e.Changes.Bump()
	return e.UpdateState()
}

// DownloadUpdate starts downloading the newest update.
func (e *Engine) DownloadUpdate() (UpdateStatus, error) {
	_, err := e.updater().DownloadNewest(e.updChannel(), e.updateDownloaded)
	e.Changes.Bump()
	return e.UpdateState(), err
}

func (e *Engine) updateDownloaded(st update.Status) {
	e.Changes.Bump()
	if st.Phase != update.Ready || st.Latest == nil {
		return
	}
	if _, seen := updNotified.LoadOrStore("ready:"+st.Latest.Version, true); seen {
		return
	}
	s := e.Store.Get().Settings
	when := "Open LocalSites to restart now, or choose to install it when you quit."
	switch {
	case s.UpdateMode == "auto":
		when = "It installs when you quit LocalSites, or tonight if it's still open."
	case updateStatus(st, s).OnQuit:
		when = "It installs when you quit LocalSites. You can also restart now from Settings → Updates."
	}
	e.Notify(notices.Notice{Kind: notices.KindUpdate, Title: "LocalSites " + st.Latest.Version + " is ready", Text: when, Open: "view:settings/updates"})
}

// UpdateTick runs hourly in the service: with automatic checks on, check once a day, then tell the
// person, or download, as they chose.
func (e *Engine) UpdateTick() {
	s := e.Store.Get().Settings
	if !s.UpdateAutoCheck {
		return
	}
	u := e.updater()
	if st := u.Status(); time.Since(st.LastCheck) < 23*time.Hour || st.Phase == update.Downloading || st.Phase == update.Installing {
		return
	}
	st := u.Check(e.updChannel())
	e.Changes.Bump()
	if st.Latest == nil || (st.Phase != update.Available && st.Phase != update.Ready) || s.UpdateSkip == st.Latest.Version {
		return
	}
	if s.UpdateMode == "download" || s.UpdateMode == "auto" {
		if st.Phase == update.Available {
			_, _ = u.Download(e.updateDownloaded)
		}
		return
	}
	if _, seen := updNotified.LoadOrStore("found:"+st.Latest.Version, true); !seen {
		title := "LocalSites " + st.Latest.Version + " is available"
		if st.Latest.Security {
			title += " (security fix)"
		}
		e.Notify(notices.Notice{Kind: notices.KindUpdate, Title: title, Text: "Open Settings → Updates to see what's new and install it.", Open: "view:settings/updates"})
	}
}

// InstallUpdate swaps the app for the downloaded version (or, with rollback, for the kept one).
// appExe is the running app's executable, appPID its process; then is what starts afterwards:
// "open" (the app), "open-bg" (the app, without taking focus) or "service" (only the background service).
// The service stops right after this returns; the helper waits for it and the app to quit.
func (e *Engine) InstallUpdate(appExe string, appPID int, then string, rollback bool) error {
	switch then {
	case "open", "open-bg", "service":
	default:
		return errors.New("then must be open, open-bg or service")
	}
	if appPID <= 1 {
		return errors.New("app_pid is required")
	}
	if goruntime.GOOS == "linux" {
		if rollback {
			return errors.New("on Linux, install the older package from the release page to go back")
		}
		return e.installLinuxPackage(appExe, appPID, then)
	}
	app, err := update.BundleOf(appExe)
	if err != nil {
		return err
	}
	u := e.updater()
	p, err := u.Prepare(app, rollback)
	if err != nil {
		return err
	}
	if rollback && update.Less(p.FromVer, "1.11.0") { // it would drop the pointer to them on its first save
		if names := e.sitesWithKeys(); len(names) > 0 {
			u.Cancel(p, rollback)
			return fmt.Errorf("version %s doesn’t know protected keys. First put them back in .env (Settings → Keys) for: %s. A hidden project has to be shown again first", p.FromVer, strings.Join(names, ", "))
		}
	}
	p.Wait, p.Then = []int{appPID, os.Getpid()}, then
	// the helper gives the vault key to the new app (only when an app starts to receive it)
	p.Rollback = rollback
	p.Handover = secrets.VaultInUse() && then != "service" && (!rollback || p.WantHash != "")
	p.ConfigFrom, err = e.backupConfig(p.ToVer)
	if err == nil {
		var self string
		self, err = os.Executable()
		if err == nil && rollback && update.Less(p.FromVer, "1.9.0") {
			err = secrets.MoveBack(e.Secrets) // older versions only find passwords saved the old way
		}
		if err == nil {
			err = update.Spawn(self, p)
		}
	}
	if err != nil {
		u.Cancel(p, rollback)
		return err
	}
	return nil
}

// backupConfig copies the settings file before the app changes, keeping the newest three.
func (e *Engine) backupConfig(ver string) (string, error) {
	dir := filepath.Join(e.P.Data, "updates", "config-backups")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	b, err := os.ReadFile(filepath.Join(e.P.Config, "localsites.json"))
	if err != nil {
		return "", err
	}
	dst := filepath.Join(dir, "localsites-"+ver+"-"+time.Now().Format("20060102-150405")+".json")
	if err := os.WriteFile(dst, b, 0o600); err != nil {
		return "", err
	}
	old, _ := filepath.Glob(filepath.Join(dir, "localsites-*.json"))
	sort.Slice(old, func(i, j int) bool {
		a, _ := os.Stat(old[i])
		b, _ := os.Stat(old[j])
		return a != nil && b != nil && a.ModTime().After(b.ModTime())
	})
	for i, f := range old {
		if i >= 3 {
			_ = os.Remove(f)
		}
	}
	return dst, nil
}
