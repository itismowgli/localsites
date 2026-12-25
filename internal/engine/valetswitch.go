package engine

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/localsites/localsites/internal/config"
	"github.com/localsites/localsites/internal/frontdoor"
)

// Moving a Mac from Laravel Valet to LocalSites' own front door and back, with one password prompt. The root
// script makes the change, then waits for LocalSites to say that the projects still open; without that "yes"
// it puts everything back itself, so a failure never needs a second password. None of Valet's files change:
// its web server is only disabled in launchd.

// valetNginxJobs are the names Homebrew gives nginx in launchd.
var valetNginxJobs = []string{"homebrew.mxcl.nginx", "sh.brew.nginx"}

// loadedNginxJobs are the ones launchd runs for the whole system, as Valet does (replaced in tests).
var loadedNginxJobs = func() (jobs []string) {
	if goruntime.GOOS != "darwin" || os.Getenv("LOCALSITES_HOME") != "" { // a sandbox must not touch the Mac's Valet
		return nil
	}
	for _, j := range valetNginxJobs {
		if exec.Command("/bin/launchctl", "print", "system/"+j).Run() == nil {
			jobs = append(jobs, j)
		}
	}
	return jobs
}

// webPortUser finds another program that has a whole web port. Valet's nginx can share the port with it, because it
// asks for 127.0.0.1 only; LocalSites isn't root and has to ask for the whole port (see listenLocal in frontdoor).
// So: does anything answer on this Mac's other addresses? shortcut: a program that has only the IPv4 side goes
// unseen while the Mac is offline; the switch then fails and Valet is put back. Replaced in tests.
var webPortUser = func() (port int, program string) {
	if goruntime.GOOS != "darwin" || os.Getenv("LOCALSITES_HOME") != "" {
		return 0, ""
	}
	hosts := []string{"::1"}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLoopback() {
			hosts = append(hosts, n.IP.String())
		}
	}
	port, server := answeringPort(hosts, webPorts)
	if port == 0 {
		return 0, ""
	}
	if out, _ := exec.Command("/bin/launchctl", "print", "system/org.apache.httpd").Output(); port == webPorts[0] && strings.HasPrefix(server, "Apache") && strings.Contains(string(out), "state = running") {
		return port, "macOS’s own web server (Apache)"
	}
	return port, "Another program"
}

// answeringPort is the first port on which a web server other than nginx answers, and that server's name. Without a
// proper answer (it could be a slow Valet) the switch goes ahead: it puts Valet back if the port isn't free.
func answeringPort(hosts []string, ports [2]int) (port int, server string) {
	c := &http.Client{Timeout: time.Second, Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}, // only asks who is there
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for i, port := range ports {
		for _, h := range hosts {
			addr := net.JoinHostPort(h, strconv.Itoa(port))
			res, err := c.Head([2]string{"http://", "https://"}[i] + addr + "/")
			if err != nil {
				continue
			}
			res.Body.Close()
			if server = res.Header.Get("Server"); !strings.HasPrefix(server, "nginx") { // an old Valet asks for the whole port itself
				return port, server
			}
		}
	}
	return 0, ""
}

// answer is what an address gives through the system's own name lookup and certificate check.
type answer struct {
	status int
	ours   bool // the certificate is LocalSites'
}

// askAddress is replaced in tests.
var askAddress = func(url string) (answer, bool) {
	client := &http.Client{Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
	req, err := http.NewRequest(http.MethodHead, url, nil)
	if err != nil {
		return answer{}, false
	}
	res, err := client.Do(req)
	if err != nil {
		return answer{}, false
	}
	res.Body.Close()
	return answer{res.StatusCode, res.TLS != nil && len(res.TLS.PeerCertificates) > 0 && res.TLS.PeerCertificates[0].Issuer.CommonName == caName}, true
}

// Time limits (tests shorten them).
var (
	switchPorts  = 40 * time.Second // for macOS to free the ports: it holds them while connections to nginx, which is root's, end
	switchCheck  = 20 * time.Second // for every project to open after a switch
	switchPrompt = 9 * time.Minute  // for the person to answer the password prompt
	webPorts     = [2]int{80, 443}
)

// valetBefore is what going back needs.
type valetBefore struct {
	FrontDoor string   `json:"front_door"` // the setting before the switch
	Resolver  *string  `json:"resolver"`   // the .test lookup file before it, nil when there was none
	Jobs      []string `json:"jobs"`       // launchd jobs that were stopped
}

func (e *Engine) valetBeforeFile() string { return filepath.Join(e.P.Config, "valet-before.json") }

func (e *Engine) loadValetBefore() (b valetBefore, ok bool) {
	raw, err := os.ReadFile(e.valetBeforeFile())
	if err != nil || json.Unmarshal(raw, &b) != nil {
		return b, false
	}
	for _, j := range b.Jobs { // these names go to a root script
		if !slices.Contains(valetNginxJobs, j) {
			return valetBefore{}, false
		}
	}
	return b, len(b.Jobs) > 0
}

// ValetSwitch says which switch is possible now, and what it would change.
type ValetSwitch struct {
	To        string   `json:"to"`         // "localsites", "valet", or "" when there is nothing to switch
	Running   []string `json:"running"`    // addresses of the projects LocalSites runs
	Served    int      `json:"served"`     // projects in the projects folders that Valet serves
	ValetDown bool     `json:"valet_down"` // Valet's PHP isn't running, so those don't open now
	ValetOnly []string `json:"valet_only"` // addresses Valet has that belong to no project here
	Blocked   string   `json:"blocked"`    // another program has a web port, so the switch can't work now
	Fix       string   `json:"fix"`        // the Terminal command that stops it, when LocalSites knows it
}

func (e *Engine) ValetSwitch() ValetSwitch {
	v := ValetSwitch{Running: []string{}, ValetOnly: []string{}}
	_, installed := findValet()
	_, before := e.loadValetBefore()
	switch {
	case installed && before && (e.Front.Name() == "builtin" || len(loadedNginxJobs()) == 0): // the second: the Mac stopped halfway
		v.To = "valet"
	case e.Front.Name() == "valet" && len(loadedNginxJobs()) > 0:
		v.To = "localsites"
	default:
		return v
	}
	if v.To == "localsites" {
		if port, program := webPortUser(); port != 0 {
			v.Blocked = fmt.Sprintf("%s is using port %d", program, port)
			if strings.HasPrefix(program, "macOS") {
				v.Fix = "sudo /usr/sbin/apachectl stop" // the full path: Homebrew has an apachectl too
			}
		}
	}
	known := map[string]bool{}
	for _, s := range e.Sites() {
		known[s.Domain] = true
		switch {
		case s.ServedBy == "valet":
			v.Served++
			v.ValetDown = v.ValetDown || s.ValetDown
		case s.Enabled:
			v.Running = append(v.Running, s.Domain)
		}
	}
	if v.To == "localsites" {
		only := map[string]bool{}
		files, _ := readDir(filepath.Join(e.P.Home, ".config", "valet", "Nginx"))
		for _, f := range files {
			if !strings.HasPrefix(f.Name(), ".") {
				only[f.Name()] = true
			}
		}
		for _, vi := range e.valetSites() {
			only[vi.Domain] = true
		}
		for d := range only {
			if !known[d] {
				v.ValetOnly = append(v.ValetOnly, d)
			}
		}
		sort.Strings(v.ValetOnly)
	}
	return v
}

// Both scripts get contents, not paths (see macDomainsScript), and remove $dir/wait when they are ready for LocalSites to act.
// Arguments: resolver folder, name ending, folder for the two sides, then what each one names.
const useLocalSitesScript = `res="$1/$2"; dir=$3; pid=$4; new=$5; ca=$6; trust=$7; shift 7
if [ "$trust" = 1 ]; then
  crt=$(mktemp) && printf %s "$ca" > "$crt" || exit 1
  security add-trusted-cert -d -r trustRoot -k /Library/Keychains/System.keychain "$crt"; ok=$?
  rm -f "$crt"
  [ $ok = 0 ] || { echo TRUST-FAILED; exit 0; }
fi
old=$(mktemp) || exit 1
had=0; [ -f "$res" ] && cp -p "$res" "$old" && had=1
back() {
  if [ "$had" = 1 ]; then cp -p "$old" "$res"; else rm -f "$res"; fi
  killall -HUP mDNSResponder 2>/dev/null
  for j in "$@"; do
    launchctl enable "system/$j"
    n=0; until launchctl bootstrap system "/Library/LaunchDaemons/$j.plist" 2>/dev/null || [ $n -ge 20 ]; do n=$((n+1)); sleep 0.5; done
  done
  rm -f "$old"
}
mkdir -p "$(dirname "$res")"
if ! { printf %s "$new" > "$res" && chmod 0644 "$res"; }; then back; echo "couldn't write $res" >&2; exit 1; fi
killall -HUP mDNSResponder 2>/dev/null
for j in "$@"; do launchctl disable "system/$j"; launchctl bootout "system/$j"; done
n=0; while nc -z 127.0.0.1 80 2>/dev/null && [ $n -lt 20 ]; do n=$((n+1)); sleep 0.5; done
rm -f "$dir/wait"
n=0; said=
while [ $n -lt 240 ] && [ -z "$said" ] && kill -0 "$pid" 2>/dev/null; do
  sleep 0.5; n=$((n+1)); said=$(head -c 3 "$dir/answer" 2>/dev/null)
done
if [ "$said" = yes ]; then rm -f "$old"; echo SWITCHED; exit 0; fi
back "$@"
echo RESTORED`

const useValetScript = `res="$1/$2"; dir=$3; old=$4; shift 4
rm -f "$dir/wait"
n=0; while [ "$(head -c 3 "$dir/answer" 2>/dev/null)" != yes ] && [ $n -lt 240 ]; do n=$((n+1)); sleep 0.5; done
n=0; while nc -z 127.0.0.1 80 2>/dev/null && [ $n -lt 20 ]; do n=$((n+1)); sleep 0.5; done
if nc -z 127.0.0.1 80 2>/dev/null; then echo RESTORED; exit 0; fi # not Valet's: LocalSites or another program still has it
for j in "$@"; do launchctl enable "system/$j"; launchctl bootstrap system "/Library/LaunchDaemons/$j.plist"; done
n=0; until nc -z 127.0.0.1 80 2>/dev/null || [ $n -ge 30 ]; do n=$((n+1)); sleep 0.5; done
if nc -z 127.0.0.1 80 2>/dev/null; then
  if [ -n "$old" ]; then printf %s "$old" > "$res"; chmod 0644 "$res"; else rm -f "$res"; fi
  killall -HUP mDNSResponder 2>/dev/null
  echo SWITCHED; exit 0
fi
for j in "$@"; do launchctl disable "system/$j"; launchctl bootout "system/$j"; done
echo RESTORED`

// SwitchFrontDoor moves the .test addresses to LocalSites' own front door ("localsites") or back ("valet").
func (e *Engine) SwitchFrontDoor(to string) ([]string, error) {
	if !e.switchMu.TryLock() {
		return nil, errors.New("a switch is already running")
	}
	defer e.switchMu.Unlock()
	if to != "localsites" && to != "valet" {
		return nil, errors.New("choose localsites or valet")
	}
	v := e.ValetSwitch()
	if v.To != to {
		return nil, errors.New("there is nothing to switch: Laravel Valet isn't in charge of the addresses in a way LocalSites can take over or give back")
	}
	if v.Blocked != "" { // before the password, and before any project stops
		return nil, errors.New(v.Blocked + ". Stop it, then switch again")
	}
	dir, err := os.MkdirTemp("", "localsites-switch-*") // only this person can read or write it
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	if to == "valet" {
		return e.switchToValet(dir)
	}
	return e.switchToOwn(dir)
}

func (e *Engine) switchToOwn(dir string) ([]string, error) {
	s := e.Store.Get().Settings
	if [2]int{s.HTTPPort, s.HTTPSPort} != webPorts {
		return nil, errors.New("set the HTTP port to 80 and the HTTPS port to 443 first, so that addresses work without a port number")
	}
	if !validTLD.MatchString(s.TLD) || s.DNSPort < 1024 || s.DNSPort > 65535 {
		return nil, errors.New("invalid domain settings")
	}
	before := valetBefore{FrontDoor: s.FrontDoor, Jobs: loadedNginxJobs()}
	if b, err := os.ReadFile(filepath.Join(resolverDir, s.TLD)); err == nil {
		text := string(b)
		before.Resolver = &text
	}
	opened := map[string]int{}
	for _, site := range e.Sites() {
		if site.Enabled && site.ServedBy == "" {
			if a, ok := askAddress(site.URL); ok {
				opened[site.URL] = a.status
			}
		}
	}
	cert, err := os.ReadFile(e.CA.RootPath())
	if err != nil {
		return nil, err
	}
	raw, _ := json.MarshalIndent(before, "", "  ")
	if err := os.WriteFile(e.valetBeforeFile(), raw, 0o600); err != nil { // first: if the Mac stops halfway, the app can still go back
		return nil, err
	}
	locked := false // no Apply while the addresses change hands: it could start Valet's nginx, or LocalSites, again
	defer func() {
		if locked {
			e.applyMu.Unlock()
		}
	}()
	run := func(trust string) (string, error, error) {
		var checked error
		out, err := withRoot(dir, "LocalSites needs your password to take over the ."+s.TLD+" addresses from Laravel Valet.",
			useLocalSitesScript, append([]string{resolverDir, s.TLD, dir, strconv.Itoa(os.Getpid()), resolverContent(s.DNSPort), string(cert), trust}, before.Jobs...),
			func() {
				e.applyMu.Lock()
				locked = true
				if checked = e.takeAddresses(opened); checked != nil {
					e.returnToValet(before) // frees the ports first: launchd starts Valet's nginx only once
					_ = os.WriteFile(filepath.Join(dir, "answer"), []byte("no"), 0o600)
				} else {
					checked = os.WriteFile(filepath.Join(dir, "answer"), []byte("yes"), 0o600)
				}
			})
		return out, checked, err
	}
	trust := "1"
	if caTrusted(caName) {
		trust = "0"
	}
	out, checked, err := run(trust)
	if err == nil && strings.Contains(out, "TRUST-FAILED") {
		// This macOS only lets the person confirm it in macOS's own window. Nothing has changed yet.
		if err := trustForUser(context.Background(), e.P.Home, e.CA.RootPath()); err != nil {
			_ = os.Remove(e.valetBeforeFile())
			return nil, fmt.Errorf("nothing was changed: the LocalSites certificate isn't trusted: %w", err)
		}
		out, checked, err = run("0")
	}
	if err == nil && checked == nil && strings.Contains(out, "SWITCHED") {
		locked = false
		e.applyMu.Unlock()
		log := append([]string{"LocalSites now serves the ." + s.TLD + " addresses with its own certificate. Laravel Valet's web server is off"}, e.Apply()...)
		return log, nil
	}
	e.returnToValet(before)
	switch {
	case errors.Is(err, errPasswordCancelled):
		return nil, errPasswordCancelled
	case checked != nil:
		return nil, fmt.Errorf("switched back to Laravel Valet, because %w", checked)
	case err != nil:
		return nil, fmt.Errorf("couldn't switch: %w", err)
	}
	return nil, errors.New("switched back to Laravel Valet, because the switch took too long")
}

// takeAddresses starts the built-in front door and makes sure that what opened before opens now.
func (e *Engine) takeAddresses(opened map[string]int) error {
	s := e.Store.Get().Settings
	s.FrontDoor = "builtin"
	b, isBuiltin := e.pickFrontDoor(s).(*frontdoor.Builtin)
	if !isBuiltin {
		return errors.New("LocalSites' own web server isn't available")
	}
	for deadline := time.Now().Add(switchPorts); ; time.Sleep(250 * time.Millisecond) {
		err := b.Start()
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			return err
		}
	}
	e.Front = b
	if _, err := b.Sync(e.lastRoutes); err != nil {
		return err
	}
	opened["https://localsites-check."+s.TLD] = http.StatusNotFound // also with no project on: name, port and certificate work
	deadline := time.Now().Add(switchCheck)
	for url, was := range opened {
		for {
			a, ok := askAddress(url)
			if ok && a.ours && (a.status != http.StatusBadGateway || was == http.StatusBadGateway) {
				break
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("%s didn't open with LocalSites' certificate", strings.TrimPrefix(url, "https://"))
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	return e.Store.Update(func(c *config.Config) error { c.Settings.FrontDoor = "builtin"; return nil })
}

// returnToValet makes LocalSites use Valet again, as before a switch.
func (e *Engine) returnToValet(before valetBefore) {
	if b, ok := e.Front.(*frontdoor.Builtin); ok {
		b.Stop()
	}
	_ = e.Store.Update(func(c *config.Config) error { c.Settings.FrontDoor = before.FrontDoor; return nil })
	_ = os.Remove(e.valetBeforeFile())
	e.Front = e.pickFrontDoor(e.Store.Get().Settings)
}

func (e *Engine) switchToValet(dir string) ([]string, error) {
	before, ok := e.loadValetBefore()
	s := e.Store.Get().Settings
	if !ok || !validTLD.MatchString(s.TLD) {
		return nil, errors.New("LocalSites doesn't know what to go back to")
	}
	old := ""
	if before.Resolver != nil {
		old = *before.Resolver
	}
	locked := false // as in switchToOwn
	out, err := withRoot(dir, "LocalSites needs your password to give the ."+s.TLD+" addresses back to Laravel Valet.",
		useValetScript, append([]string{resolverDir, s.TLD, dir, old}, before.Jobs...), func() {
			e.applyMu.Lock()
			locked = true
			if b, ok := e.Front.(*frontdoor.Builtin); ok {
				b.Stop()
			}
			_ = os.WriteFile(filepath.Join(dir, "answer"), []byte("yes"), 0o600)
		})
	switched := err == nil && strings.Contains(out, "SWITCHED")
	if switched {
		e.returnToValet(before)
	}
	if locked {
		e.applyMu.Unlock()
	}
	if switched {
		return append([]string{"Laravel Valet serves the ." + s.TLD + " addresses again"}, e.Apply()...), nil
	}
	e.Apply() // starts the built-in front door again if it was stopped
	if errors.Is(err, errPasswordCancelled) {
		return nil, errPasswordCancelled
	}
	if err != nil {
		return nil, fmt.Errorf("couldn't switch: %w", err)
	}
	return nil, errors.New("LocalSites still serves the addresses, because Laravel Valet's web server didn't start")
}

// withRoot runs a script as root and calls ready once, when the script says it is LocalSites' turn. The time limit
// is for the password prompt only: stopping osascript later wouldn't stop the script.
func withRoot(dir, prompt, script string, args []string, ready func()) (string, error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	prompted := time.AfterFunc(switchPrompt, cancel)
	defer prompted.Stop()
	wait := filepath.Join(dir, "wait")
	if err := os.WriteFile(wait, nil, 0o600); err != nil {
		return "", err
	}
	type result struct {
		out string
		err error
	}
	done := make(chan result, 1)
	go func() {
		out, err := runAdmin(ctx, prompt, script, args...)
		done <- result{out, err}
	}()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case r := <-done:
			return r.out, r.err
		case <-tick.C:
			if !exists(wait) {
				if prompted.Stop() { // else it is too late: with no answer the script puts everything back
					ready()
				}
				r := <-done
				return r.out, r.err
			}
		}
	}
}
