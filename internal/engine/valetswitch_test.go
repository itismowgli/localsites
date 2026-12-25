package engine

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/localsites/localsites/internal/config"
)

// fakeMac puts stand-ins for the macOS commands on PATH: launchctl keeps each job's state in a file, and nc says
// whether anything listens on port 80.
func fakeMac(t *testing.T) (dir string) {
	t.Helper()
	if goruntime.GOOS == "windows" {
		t.Skip("the scripts are for macOS")
	}
	dir = t.TempDir()
	put := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\necho \"$(basename \"$0\") $*\" >> \""+dir+"/calls\"\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	put("security", `[ ! -f "`+dir+`/no-trust" ]`)
	put("killall", "exit 0")
	put("sleep", "exec /bin/sleep 0.01")
	put("nc", `[ -f "`+dir+`/nginx" ]`)
	put("launchctl", `case "$1" in
disable) touch "`+dir+`/disabled";; enable) rm -f "`+dir+`/disabled";;
bootout) rm -f "`+dir+`/nginx";; bootstrap) [ ! -f "`+dir+`/disabled" ] && [ ! -f "`+dir+`/broken" ] && touch "`+dir+`/nginx";; esac`)
	_ = os.WriteFile(filepath.Join(dir, "nginx"), nil, 0o600)
	return dir
}

func (e *Engine) testSwitch(t *testing.T, mac string) {
	t.Helper()
	oldAdmin, oldJobs, oldAsk, oldTrust, oldUser, oldRes, oldCheck, oldPortsWait := runAdmin, loadedNginxJobs, askAddress, caTrusted, trustForUser, resolverDir, switchCheck, switchPorts
	t.Cleanup(func() {
		runAdmin, loadedNginxJobs, askAddress, caTrusted, trustForUser, resolverDir, switchCheck, switchPorts = oldAdmin, oldJobs, oldAsk, oldTrust, oldUser, oldRes, oldCheck, oldPortsWait
	})
	switchPorts = 2 * time.Second
	resolverDir, switchCheck = filepath.Join(mac, "resolver"), 300*time.Millisecond
	loadedNginxJobs = func() []string { return []string{"sh.brew.nginx"} }
	caTrusted = func(string) bool { return false }
	askAddress = func(string) (answer, bool) { return answer{404, true}, true }
	runAdmin = func(_ context.Context, _, script string, args ...string) (string, error) {
		cmd := exec.Command("/bin/sh", append([]string{"-c", script, "sh"}, args...)...)
		cmd.Env = append(os.Environ(), "PATH="+mac+":/usr/bin:/bin")
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
}

func has(p string) bool { _, err := os.Stat(p); return err == nil }

const valetResolver = "nameserver 127.0.0.1\n"

// runOwn runs the script that takes over from Valet, and answers it as LocalSites would.
func runOwn(t *testing.T, mac, answer string, pid int, trust string) (string, string) {
	t.Helper()
	res, dir := filepath.Join(mac, "resolver"), t.TempDir()
	_ = os.MkdirAll(res, 0o755)
	_ = os.WriteFile(filepath.Join(res, "test"), []byte(valetResolver), 0o644)
	out, err := withRoot(dir, "", useLocalSitesScript, []string{res, "test", dir, strconv.Itoa(pid), resolverContent(5354), "CERT", trust, "sh.brew.nginx"}, func() {
		if pid == os.Getpid() && (has(filepath.Join(mac, "nginx")) || !has(filepath.Join(mac, "disabled")) || !resolverOK("darwin", "test", 5354)) {
			t.Error("LocalSites' turn, but Valet still has the addresses")
		}
		if answer != "" {
			_ = os.WriteFile(filepath.Join(dir, "answer"), []byte(answer), 0o600)
		}
	})
	if err != nil {
		t.Fatal(err, out)
	}
	b, _ := os.ReadFile(filepath.Join(res, "test"))
	return out, string(b)
}

func TestSwitchScriptPutsValetBack(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("the scripts are for macOS")
	}
	gone := exec.Command("true")
	if err := gone.Run(); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		answer, trust string
		pid           int
		switched      bool
	}{
		"projects open":      {"yes", "0", os.Getpid(), true},
		"a project failed":   {"no", "0", os.Getpid(), false},
		"no answer":          {"", "0", os.Getpid(), false},
		"LocalSites is gone": {"", "0", gone.Process.Pid, false},
	} {
		t.Run(name, func(t *testing.T) {
			mac := fakeMac(t)
			(&Engine{}).testSwitch(t, mac)
			out, res := runOwn(t, mac, c.answer, c.pid, c.trust)
			nginx, off := has(filepath.Join(mac, "nginx")), has(filepath.Join(mac, "disabled"))
			if c.switched && (!strings.Contains(out, "SWITCHED") || nginx || !off || res == valetResolver) {
				t.Fatalf("not switched: %q nginx=%v disabled=%v %q", out, nginx, off, res)
			}
			if !c.switched && (!strings.Contains(out, "RESTORED") || !nginx || off || res != valetResolver) {
				t.Fatalf("not put back: %q nginx=%v disabled=%v %q", out, nginx, off, res)
			}
		})
	}
}

func TestSwitchScriptStopsWithoutTrust(t *testing.T) {
	mac := fakeMac(t)
	(&Engine{}).testSwitch(t, mac)
	_ = os.WriteFile(filepath.Join(mac, "no-trust"), nil, 0o600)
	dir := t.TempDir()
	out, err := withRoot(dir, "", useLocalSitesScript, []string{filepath.Join(mac, "resolver"), "test", dir, "1", "/new", "/ca.crt", "1", "sh.brew.nginx"},
		func() { t.Error("went on without a trusted certificate") })
	calls, _ := os.ReadFile(filepath.Join(mac, "calls"))
	if err != nil || !strings.Contains(out, "TRUST-FAILED") || strings.Contains(string(calls), "launchctl") {
		t.Fatalf("%v %q\n%s", err, out, calls)
	}
}

func TestSwitchBackScript(t *testing.T) {
	for _, broken := range []bool{false, true} {
		mac := fakeMac(t)
		(&Engine{}).testSwitch(t, mac)
		res, dir := filepath.Join(mac, "resolver"), t.TempDir()
		_ = os.MkdirAll(res, 0o755)
		_ = os.WriteFile(filepath.Join(res, "test"), []byte(resolverContent(5354)), 0o644)
		_ = os.Remove(filepath.Join(mac, "nginx"))
		_ = os.WriteFile(filepath.Join(mac, "disabled"), nil, 0o600)
		if broken {
			_ = os.WriteFile(filepath.Join(mac, "broken"), nil, 0o600)
		}
		out, err := withRoot(dir, "", useValetScript, []string{res, "test", dir, valetResolver, "sh.brew.nginx"}, func() {
			_ = os.WriteFile(filepath.Join(dir, "answer"), []byte("yes"), 0o600)
		})
		if err != nil {
			t.Fatal(err, out)
		}
		if ours := resolverOK("darwin", "test", 5354); ours != broken || has(filepath.Join(mac, "nginx")) == broken || has(filepath.Join(mac, "disabled")) != broken {
			t.Fatalf("broken=%v: %q, our lookups=%v", broken, out, ours)
		}
	}
}

// valetEngine is an engine on a Mac with Valet, whose own front door gets free high ports.
func valetEngine(t *testing.T, mac string) *Engine {
	t.Helper()
	home, err := os.MkdirTemp("/tmp", "lsv") // short: socket paths have a limit
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("LOCALSITES_HOME", home)
	t.Setenv("LOCALSITES_SECRETS", "file")
	oldFind, oldPorts := findValet, webPorts
	t.Cleanup(func() { findValet, webPorts = oldFind, oldPorts })
	findValet = func() (string, bool) { return "/usr/bin/true", true }
	e, err := New()
	if err != nil {
		t.Fatal(err)
	}
	e.testSwitch(t, mac)
	_ = os.MkdirAll(resolverDir, 0o755)
	_ = os.WriteFile(filepath.Join(resolverDir, "test"), []byte(valetResolver), 0o644)
	free := func() int {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		return l.Addr().(*net.TCPAddr).Port
	}
	webPorts = [2]int{free(), free()}
	_ = e.Store.Update(func(c *config.Config) error {
		c.Settings.HTTPPort, c.Settings.HTTPSPort, c.Settings.DNSPort = webPorts[0], webPorts[1], free()
		c.Settings.ApachePort = free()
		return nil
	})
	t.Cleanup(func() { e.StopAll() })
	return e
}

func TestSwitchToLocalSitesAndBack(t *testing.T) {
	mac := fakeMac(t)
	e := valetEngine(t, mac)
	if to := e.ValetSwitch().To; to != "localsites" {
		t.Fatalf("offers %q", to)
	}
	builtin := "builtin"
	if _, err := e.UpdateSettings(SettingsPatch{FrontDoor: &builtin}); err == nil {
		t.Error("the plain setting took the addresses while Valet has the ports")
	}
	if _, err := e.SwitchFrontDoor("localsites"); err != nil {
		t.Fatal(err)
	}
	if !e.Front.Running() || e.Front.Name() != "builtin" || e.Store.Get().Settings.FrontDoor != "builtin" || has(filepath.Join(mac, "nginx")) {
		t.Fatalf("not switched: %s, %q", e.Front.Name(), e.Store.Get().Settings.FrontDoor)
	}
	if to := e.ValetSwitch().To; to != "valet" {
		t.Fatalf("offers %q to go back", to)
	}
	if _, err := e.SwitchFrontDoor("valet"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(resolverDir, "test"))
	if e.Front.Name() != "valet" || e.Store.Get().Settings.FrontDoor != "auto" || string(b) != valetResolver || !has(filepath.Join(mac, "nginx")) || has(e.valetBeforeFile()) {
		t.Fatalf("not back: %s, %q, %q", e.Front.Name(), e.Store.Get().Settings.FrontDoor, b)
	}
}

func TestSwitchFailureLeavesValetInCharge(t *testing.T) {
	for name, c := range map[string]struct {
		change func(mac string)
		want   string
	}{
		"address doesn't open": {func(string) { askAddress = func(string) (answer, bool) { return answer{}, false } }, "didn't open"},
		"other certificate":    {func(string) { askAddress = func(string) (answer, bool) { return answer{200, false}, true } }, "didn't open"},
		"cancelled": {func(string) {
			runAdmin = func(context.Context, string, string, ...string) (string, error) { return "", errPasswordCancelled }
		}, errPasswordCancelled.Error()},
		"certificate refused": {func(mac string) {
			_ = os.WriteFile(filepath.Join(mac, "no-trust"), nil, 0o600)
			trustForUser = func(context.Context, string, string) error { return errors.New("no") }
		}, "nothing was changed"},
	} {
		t.Run(name, func(t *testing.T) {
			mac := fakeMac(t)
			e := valetEngine(t, mac)
			c.change(mac)
			_, err := e.SwitchFrontDoor("localsites")
			b, _ := os.ReadFile(filepath.Join(resolverDir, "test"))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("said %v", err)
			}
			if e.Front.Name() != "valet" || e.Store.Get().Settings.FrontDoor != "auto" || !has(filepath.Join(mac, "nginx")) || string(b) != valetResolver || has(e.valetBeforeFile()) {
				t.Fatalf("Valet isn't back: %s, %q, %q", e.Front.Name(), e.Store.Get().Settings.FrontDoor, b)
			}
		})
	}
}

func TestSwitchWaitsForThePorts(t *testing.T) {
	mac := fakeMac(t)
	e := valetEngine(t, mac)
	l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", webPorts[1]))
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(1500*time.Millisecond, func() { l.Close() }) // macOS holds the ports for a while after nginx stops
	if _, err := e.SwitchFrontDoor("localsites"); err != nil {
		t.Fatal(err)
	}
}

func TestSwitchOffersTheWayBackAfterAPowerCut(t *testing.T) {
	e := valetEngine(t, fakeMac(t))
	_ = os.WriteFile(e.valetBeforeFile(), []byte(`{"front_door":"auto","jobs":["sh.brew.nginx"]}`), 0o600)
	loadedNginxJobs = func() []string { return nil }
	if to := e.ValetSwitch().To; to != "valet" {
		t.Fatalf("offers %q", to)
	}
}

func TestSwitchTrustsForThePersonWhenRootMayNot(t *testing.T) {
	mac := fakeMac(t)
	e := valetEngine(t, mac)
	_ = os.WriteFile(filepath.Join(mac, "no-trust"), nil, 0o600)
	asked := 0
	trustForUser = func(context.Context, string, string) error { asked++; return nil }
	if _, err := e.SwitchFrontDoor("localsites"); err != nil || asked != 1 {
		t.Fatal(err, asked)
	}
}

func TestSwitchBackScriptWithPortTaken(t *testing.T) {
	mac := fakeMac(t) // its port 80 answers from the start, as when LocalSites didn't stop
	(&Engine{}).testSwitch(t, mac)
	dir := t.TempDir()
	out, err := withRoot(dir, "", useValetScript, []string{filepath.Join(mac, "resolver"), "test", dir, valetResolver, "sh.brew.nginx"}, func() {
		_ = os.WriteFile(filepath.Join(dir, "answer"), []byte("yes"), 0o600)
	})
	calls, _ := os.ReadFile(filepath.Join(mac, "calls"))
	if err != nil || strings.Contains(out, "SWITCHED") || strings.Contains(string(calls), "launchctl") {
		t.Fatalf("%v %q\n%s", err, out, calls)
	}
}

func TestLoadValetBeforeRefusesOtherJobs(t *testing.T) {
	e := valetEngine(t, fakeMac(t))
	_ = os.WriteFile(e.valetBeforeFile(), []byte(`{"jobs":["com.apple.sshd"]}`), 0o600)
	if _, ok := e.loadValetBefore(); ok {
		t.Fatal("a job that isn't Valet's nginx was accepted")
	}
}

func TestWithRootCancelled(t *testing.T) {
	old := runAdmin
	defer func() { runAdmin = old }()
	runAdmin = func(context.Context, string, string, ...string) (string, error) { return "", errPasswordCancelled }
	if _, err := withRoot(t.TempDir(), "", "", nil, func() { t.Error("ran") }); !errors.Is(err, errPasswordCancelled) {
		t.Fatal(err)
	}
}

func TestSwitchNamesTheProgramOnAWebPort(t *testing.T) {
	server := func(name string, wait time.Duration) int {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			time.Sleep(wait)
			w.Header().Set("Server", name)
		}))
		t.Cleanup(srv.Close)
		return srv.Listener.Addr().(*net.TCPAddr).Port
	}
	here, apache := []string{"127.0.0.1"}, server("Apache/2.4.67 (Unix)", 0)
	if port, name := answeringPort(here, [2]int{apache, 1}); port != apache || name != "Apache/2.4.67 (Unix)" {
		t.Fatalf("got %d %q", port, name)
	}
	for _, valet := range []int{server("nginx/1.29", 0), server("nginx/1.29", 1200*time.Millisecond)} { // a slow one too
		if port, _ := answeringPort(here, [2]int{valet, 1}); port != 0 {
			t.Fatal("Valet's own nginx counted as another program")
		}
	}

	mac := fakeMac(t)
	e := valetEngine(t, mac)
	old := webPortUser
	webPortUser = func() (int, string) { return 80, "macOS’s own web server (Apache)" }
	defer func() { webPortUser = old }()
	if v := e.ValetSwitch(); v.Fix != "sudo /usr/sbin/apachectl stop" {
		t.Fatalf("%+v", v)
	}
	if _, err := e.SwitchFrontDoor("localsites"); err == nil || !strings.Contains(err.Error(), "port 80") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(mac, "calls")); err == nil {
		t.Fatal("something changed on the Mac before the refusal")
	}
}
