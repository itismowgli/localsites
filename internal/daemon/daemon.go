// Package daemon runs the LocalSites background service and starts it on demand.
package daemon

import (
	"encoding/json"
	"fmt"
	"github.com/localsites/localsites/internal/secrets"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/localsites/localsites/internal/api"
	"github.com/localsites/localsites/internal/config"
	"github.com/localsites/localsites/internal/engine"
	"github.com/localsites/localsites/internal/notices"
	"github.com/localsites/localsites/internal/notify"
	"github.com/localsites/localsites/internal/paths"
	"github.com/localsites/localsites/internal/platform"
	"github.com/localsites/localsites/internal/problems"
	"github.com/localsites/localsites/internal/proc"
	"github.com/localsites/localsites/internal/terminal"
	"github.com/localsites/localsites/internal/update"
	"github.com/localsites/localsites/internal/version"
)

// useSystemCertificates drops the variables with which whoever started the service could choose the certificates
// it trusts (Go follows them on the Mac and Windows too since 1.27). Linux keeps them: some systems need them.
func useSystemCertificates() {
	if runtime.GOOS != "linux" {
		os.Unsetenv("SSL_CERT_FILE")
		os.Unsetenv("SSL_CERT_DIR")
	}
}

// Run starts every service and serves the API until SIGINT/SIGTERM, then stops everything.
func Run() error {
	useSystemCertificates()
	hideMemory()
	platform.LookupOutside()
	if err := paths.Default().Ensure(); err != nil { // before anything is written there
		return err
	}
	// a fatal Go crash of this process is written to a file and becomes a problem on the next start
	problems.CaptureCrashes(filepath.Join(paths.Default().Data, "problems"), "service")
	e, err := engine.New()
	if err != nil {
		return err
	}
	logf, _ := os.OpenFile(filepath.Join(e.P.Logs, "localsites.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if logf != nil {
		log.SetOutput(logf)
	}
	notify.AppFile = filepath.Join(e.P.Data, "app-path") // the app writes its location there (see notify.Send)
	lock, err := lockData(e.P.Data)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := stopOldService(filepath.Join(e.P.Logs, "localsites.log")); err != nil {
		return err
	}
	srv := &api.Server{E: e, Quit: make(chan struct{})}
	if err := srv.Listen(); err != nil {
		return err
	}
	defer srv.Close() // runs after StopAll below: the socket disappears only once everything has stopped
	log.Printf("LocalSites started (pid %d)", os.Getpid())
	for _, l := range e.Apply() {
		log.Print(l)
	}
	terminal.Refresh(e.P.Bin, terminal.BundledCLI()) // shims from an older version get the current text
	go watchProcesses(e)                             // tell the person about crashes and finished installs
	e.ProblemStore().Collect(e.P.Home)
	go func() { // LocalSites MySQL sleeps when nothing has needed it for 20 minutes
		for {
			time.Sleep(time.Minute)
			e.ProblemStore().Collect(e.P.Home) // crash traces and macOS crash reports (one directory listing)
			e.SampleUptime(time.Now())         // was each switched-on project being served (Overview's uptime bars)
			if e.StopIdleMySQL() {
				log.Print("Stopped LocalSites MySQL (idle; it starts again when needed)")
			}
		}
	}()
	go e.AutoFetchLoop() // remotes are fetched every 10 minutes (never pulled)
	go func() {          // shares about to end, or ended by themselves
		for {
			time.Sleep(30 * time.Second)
			e.WatchShares(time.Now())
		}
	}()
	go func() { // app updates: a daily check only when the person turned it on
		if r := e.UpdateState().Result; r != "" {
			log.Print(r)
			e.Notify(notices.Notice{Kind: notices.KindUpdate, Title: "LocalSites", Text: r, Open: "view:settings/updates"})
			if strings.HasPrefix(r, "The last update didn't install") {
				e.AddProblem(problems.KindUpdate, r, "")
			}
		}
		for {
			time.Sleep(time.Minute)
			e.UpdateTick()
			time.Sleep(59 * time.Minute)
		}
	}()
	go func() { // keep logs from growing without limit
		for {
			for _, f := range e.RotateLogs() {
				log.Printf("Rotated %s", f)
			}
			e.CleanAutoBackups()
			time.Sleep(30 * time.Minute)
		}
	}()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	select {
	case <-sig:
	case <-srv.Quit:
	}
	log.Print("Stopping")
	for _, l := range e.StopAll() {
		log.Print(l)
	}
	return nil
}

// stoppedFromOutside: the service was asked to stop by a signal someone sent it (macOS ending a
// force-quit app's processes, a logout, a kill command), not a crash: it's restarted, but not reported.
func stoppedFromOutside(lastErr string) bool {
	switch lastErr {
	case "signal: terminated", "signal: interrupt", "signal: hangup":
		return true
	}
	return false
}

// serviceDetail is the error and the end of a service's log, for a problem report.
func serviceDetail(e *engine.Engine, name string, st proc.Status) string {
	d := "Last error: " + st.LastErr
	if spec, ok := e.Sup.Spec(name); ok && spec.Log != "" {
		d += "\n\nEnd of " + filepath.Base(spec.Log) + ":\n" + engine.LogTail(spec.Log, 60)
	}
	return d
}

// ApplyUpdate is the update helper (`LocalSites update-apply <plan>`): it swaps the app once the app and
// the service have quit, then starts whatever was running before, from the new app (or the old one if
// the swap failed and was undone).
func ApplyUpdate(planFile string) error {
	p, err := update.Apply(planFile)
	if p.To == "" {
		return err
	}
	if err != nil {
		notify.Send("LocalSites update didn't install", err.Error())
	}
	then := p.Then
	if then == "service" && err == nil && p.Handover && secrets.VaultInUse() {
		then = "open-bg" // only the app can take the key, so it starts hidden in the menu bar and starts the service
		p.Then = then
	}
	switch then {
	case "open", "open-bg":
		var h *keyHandover
		if err == nil {
			h = prepareHandover(p)
		}
		if oerr := openApp(p, h); oerr != nil {
			h.abandon()
		} else {
			h.serve(p)
		}
	case "service":
		if _, serr := Ensure(filepath.Join(p.To, "Contents", "MacOS", "LocalSites")); serr != nil && err == nil {
			err = serr
		}
	}
	return err
}

// Ensure returns a client, starting the background service if it is not running.
// self is the executable to launch with the "daemon" argument.
func Ensure(self string) (*api.Client, error) {
	p := paths.Default()
	if c, err := api.Dial(p); err == nil {
		return c, nil
	} else if api.Answered(err) { // it's running and said no (the gate): tell the person, start nothing
		return nil, err
	}
	if err := p.Ensure(); err != nil {
		return nil, err
	}
	out, err := os.OpenFile(filepath.Join(p.Logs, "daemon-stdout.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	defer out.Close()
	cmd := exec.Command(self, "daemon")
	cmd.Stdout, cmd.Stderr = out, out
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	_ = cmd.Process.Release()
	deadline := time.Now().Add(90 * time.Second) // first start may initialize MySQL
	for time.Now().Before(deadline) {
		c, err := api.Dial(p)
		if err == nil {
			return c, nil
		}
		if api.Answered(err) {
			return nil, err
		}
		time.Sleep(250 * time.Millisecond)
	}
	return nil, fmt.Errorf("LocalSites did not start; see %s", filepath.Join(p.Logs, "daemon-stdout.log"))
}

// EnsureCurrent is Ensure for the app: a service older than this app (left running when the app was replaced
// by hand, or started by an old copy) is stopped and started again from self.
func EnsureCurrent(self string) (*api.Client, error) {
	c, err := Ensure(self)
	if err != nil {
		return nil, err
	}
	if !olderService(c) {
		return c, nil
	}
	if _, err := c.As("app").Call("quit", nil); err != nil {
		return c, nil // it said no: an older service is better than none
	}
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		// its socket goes only once everything has stopped; another program may start the new one first
		if c, err := api.Dial(paths.Default()); err != nil && !api.Answered(err) || err == nil && !olderService(c) {
			break
		}
	}
	return Ensure(self)
}

func olderService(c *api.Client) bool {
	var v struct {
		Version string `json:"version"`
	}
	raw, err := c.As("app").Call("version", nil) // unnamed, it would wait at the gate for 90 seconds
	return err == nil && json.Unmarshal(raw, &v) == nil && v.Version != "" && update.Less(v.Version, version.Version)
}

// watchProcesses sends a notification when a service had to be restarted after a crash, and when a
// background install (dependencies, add-on, tunnel client) finishes.
func watchProcesses(e *engine.Engine) {
	restarts := map[string]int{}
	installing := map[string]bool{}
	gaveUp := map[string]bool{}
	lastCrash := map[string]time.Time{}
	for {
		time.Sleep(10 * time.Second)
		for _, n := range e.Sup.Names() {
			st := e.Sup.Status(n)
			if st.Restarts > restarts[n] && !stoppedFromOutside(st.LastErr) && time.Since(lastCrash[n]) > 5*time.Minute {
				lastCrash[n] = time.Now()
				e.Notify(notices.Notice{Kind: notices.KindCrash, Title: friendlyName(n) + " stopped unexpectedly",
					Text: "It was restarted. Logs has the details.", Ref: n, Open: "log:" + n})
				e.AddProblem(problems.KindService, friendlyName(n)+" stopped unexpectedly", serviceDetail(e, n, st))
			}
			if strings.Contains(st.LastErr, "gave up") && !gaveUp[n] {
				e.AddProblem(problems.KindService, friendlyName(n)+" keeps crashing and was stopped", serviceDetail(e, n, st))
			}
			gaveUp[n] = strings.Contains(st.LastErr, "gave up")
			restarts[n] = st.Restarts
			if strings.Contains(n, "install") {
				if installing[n] && !st.Running {
					text, open := "Open LocalSites to see the result.", "view:services"
					if folder := installFolder(e, n); folder != "" {
						open = "proj:" + folder
					}
					e.Notify(notices.Notice{Kind: notices.KindInstall, Title: friendlyName(n) + " finished", Text: text, Ref: n, Open: open})
					if st.LastErr != "" && st.LastErr != "finished" {
						e.AddProblem(problems.KindInstall, friendlyName(n)+" failed", serviceDetail(e, n, st))
					}
				}
				installing[n] = st.Running
			}
		}
	}
}

func friendlyName(proc string) string {
	switch {
	case proc == "apache":
		return "Apache"
	case proc == "mysql":
		return "MySQL"
	case proc == "nginx":
		return "Nginx"
	case strings.HasPrefix(proc, "php-"):
		return "PHP " + strings.TrimPrefix(proc, "php-")
	case strings.HasPrefix(proc, "addon-install-"):
		return "Installing " + strings.TrimPrefix(proc, "addon-install-")
	case strings.HasPrefix(proc, "share-install-"):
		return "Installing " + strings.TrimPrefix(proc, "share-install-")
	case strings.HasPrefix(proc, "install-"):
		return "Installing dependencies for " + strings.TrimPrefix(proc, "install-")
	case strings.HasPrefix(proc, "addon-"):
		return strings.TrimPrefix(proc, "addon-")
	case strings.HasPrefix(proc, "app-"):
		return "The dev server of " + strings.TrimPrefix(proc, "app-")
	}
	return proc
}

// installFolder is the project an install process belongs to ("install-shop" → "shop"), when it is one.
func installFolder(e *engine.Engine, proc string) string {
	for _, s := range e.Sites() {
		if "install-"+config.Slug(s.Folder) == proc {
			return s.Folder
		}
	}
	return ""
}
