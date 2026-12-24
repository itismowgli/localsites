package engine

import (
	"archive/zip"
	"bufio"
	"context"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"strconv"
	"strings"
	"time"

	"github.com/localsites/localsites/internal/config"
	"github.com/localsites/localsites/internal/frontdoor"
	"github.com/localsites/localsites/internal/proc"
	"github.com/localsites/localsites/internal/programs"
	"github.com/localsites/localsites/internal/runtime"
)

// Check is one diagnostic result.
type Check struct {
	Area   string `json:"area"` // Runtime | Services | Domains | Certificates | Project
	Name   string `json:"name"`
	Status string `json:"status"` // ok | warn | fail | skip
	Detail string `json:"detail,omitempty"`
	Fix    string `json:"fix,omitempty"` // what to do about it, in plain words or a command
	MS     int64  `json:"ms,omitempty"`  // time taken, for network checks
}

func ok(area, name, detail string) Check {
	return Check{Area: area, Name: name, Status: "ok", Detail: detail}
}
func warn(area, name, detail, fix string) Check {
	return Check{Area: area, Name: name, Status: "warn", Detail: detail, Fix: fix}
}
func fail(area, name, detail, fix string) Check {
	return Check{Area: area, Name: name, Status: "fail", Detail: detail, Fix: fix}
}

// Doctor checks the whole setup and every switched-on project.
func (e *Engine) Doctor() []Check {
	var out []Check
	cfg := e.Store.Get()

	// Runtime
	if err := programs.CheckVC(); err != nil {
		out = append(out, warn("Runtime", "Visual C++ runtime", "missing or too old", err.Error()))
	}
	if bin, _, _, ok2 := runtime.Apache(); ok2 {
		out = append(out, ok("Runtime", "Apache installed", bin))
	} else {
		out = append(out, fail("Runtime", "Apache installed", "httpd not found", installCommand("httpd")))
	}
	if base, ok2 := runtime.MySQL(); ok2 {
		out = append(out, ok("Runtime", "MySQL 8.4 installed", base))
	} else {
		out = append(out, warn("Runtime", "MySQL 8.4 installed", "not found", installCommand("mysql@8.4")))
	}
	versions := runtime.PHPVersions()
	if len(versions) == 0 {
		out = append(out, fail("Runtime", "PHP", "no working PHP found", "brew install php"))
	}
	for _, v := range versions {
		if v.Warning != "" {
			out = append(out, warn("Runtime", "PHP "+v.Version, v.Full+": "+v.Warning, phpFix(v.Warning, "brew reinstall php@"+v.Version)))
		} else {
			detail := v.Full
			if s := runtime.PHPSupport(v.Version, time.Now()); s != "" { // for information: running an old version is the person's choice
				detail += " · " + s
			}
			out = append(out, ok("Runtime", "PHP "+v.Version, detail))
		}
	}
	for _, b := range runtime.BrokenPHPVersions() {
		users := 0
		for _, s := range e.Sites() {
			if s.PHP == b.Version {
				users++
			}
		}
		detail := "installed but can't start: " + b.Reason
		if users > 0 {
			detail += fmt.Sprintf(". %d project(s) are set to PHP %s", users, b.Version)
		}
		out = append(out, warn("Runtime", "PHP "+b.Version, detail, b.Fix))
	}

	// Services
	sites := e.Sites()
	out = append(out, procCheck("Apache", e.Sup.Status(procApache), true))
	out = append(out, portCheck("Services", "Apache port", fmt.Sprintf("127.0.0.1:%d", cfg.Settings.ApachePort)))
	if httpd, _, _, ok2 := runtime.Apache(); ok2 {
		conf := filepath.Join(e.P.Generated, "httpd.conf")
		if outb, err := exec.Command(httpd, "-t", "-f", conf).CombinedOutput(); err != nil {
			out = append(out, fail("Services", "Apache config", lastLine(string(outb)), "Open Logs → Apache, or run: localsites apply"))
		} else {
			out = append(out, ok("Services", "Apache config", "valid"))
		}
	}
	out = append(out, e.keysWithoutProject(sites)...)
	needPHP := map[string]bool{}
	for _, s := range sites {
		if s.Enabled {
			needPHP[s.PHP] = true
		}
	}
	for v := range needPHP {
		out = append(out, procCheck("PHP "+v, e.Sup.Status("php-"+v), true))
	}
	if m, ok2 := e.mysqlSvc(); ok2 && m.Initialized() {
		out = append(out, procCheck("MySQL 8.4", e.Sup.Status(procMySQL), true))
		out = append(out, socketCheck("Services", "MySQL 8.4 socket", m.Socket))
	}
	for _, s := range sites {
		if s.Enabled && s.DBServer == config.DBMAMP {
			out = append(out, mampFix(socketCheck("Services", "MAMP PRO MySQL (used by "+s.Folder+")", e.mysqlSocketFor(s))))
			break
		}
	}

	out = append(out, e.addonChecks()...)
	for _, p := range WaitingForAccess() {
		out = append(out, fail("Services", "Folder access", p+": macOS is asking whether LocalSites may read this folder",
			"Click Allow in the macOS prompt, or turn LocalSites on in System Settings → Privacy & Security → Files and Folders"))
	}

	// Domains and certificates
	if e.Front.Running() {
		out = append(out, ok("Domains", "Front door", e.Front.Name()))
	} else {
		fix, detail := "Start Laravel Valet: valet start", e.Front.Name()+" is not running"
		if b, isBuiltin := e.Front.(*frontdoor.Builtin); isBuiltin {
			fix = "Restart LocalSites"
			if err := b.LastError(); err != nil {
				detail = "the built-in front door can’t start: " + err.Error()
				if strings.Contains(err.Error(), "already used") {
					fix = "Quit the app that uses ports 80 and 443" + portOwners(e.Store.Get().Settings.HTTPPort, e.Store.Get().Settings.HTTPSPort) + ", then restart LocalSites"
				}
			}
		}
		out = append(out, fail("Domains", "Front door", detail, fix))
	}
	if d := e.domainsState(); d.need {
		if d.resolver {
			out = append(out, ok("Domains", "."+d.tld+" addresses", "macOS sends them to LocalSites"))
		} else {
			out = append(out, fail("Domains", "."+d.tld+" addresses", map[bool]string{true: "Linux", false: "macOS"}[d.goos == "linux"]+" doesn’t send ."+d.tld+" lookups to LocalSites yet",
				"Overview → Set up ."+d.tld+" domains (or: localsites setup fix domains)"))
		}
	}
	if d := e.domainsState(); d.need && d.goos == "linux" && !d.ports {
		out = append(out, fail("Domains", "Web ports 80 and 443", "Linux only lets system programs use ports below 1024",
			"Overview → Set up ."+d.tld+" domains (or: localsites setup fix domains)"))
	}
	out = append(out, e.trustCheck())
	if goruntime.GOOS == "linux" && e.Front.Name() == "builtin" {
		out = append(out, browserChecks(e.P.Home, e.CA.RootPath(), e.Store.Get().Settings.TLD)...)
	}

	// Projects
	for _, s := range sites {
		if s.Enabled {
			out = append(out, e.CheckSite(s.Folder)...)
		}
	}
	return append(out, e.exposureChecks(sites)...)
}

// exposureChecks: things on this computer that others could use. Valet's certificate authority key readable
// by every user (anyone with it can impersonate any website to this computer), and dev servers that listen
// on every network instead of only 127.0.0.1 (people on the same Wi-Fi can open them).
func (e *Engine) exposureChecks(sites []SiteView) []Check {
	var out []Check
	key := filepath.Join(e.P.Home, ".config", "valet", "CA", "LaravelValetCASelfSigned.key")
	if st, err := os.Stat(key); err == nil {
		if st.Mode().Perm()&0o077 != 0 {
			out = append(out, warn("Certificates", "Valet's certificate key", "other users on this computer can read "+key,
				"chmod 600 "+key))
		} else {
			out = append(out, ok("Certificates", "Valet's certificate key", "only you can read it"))
		}
	}
	ports := map[int]string{}
	for _, s := range sites {
		if s.Enabled && s.Runtime == "app" && s.Port > 0 {
			ports[s.Port] = s.Name
		}
	}
	if len(ports) == 0 {
		return out
	}
	open, err := exposedPorts()
	if err != nil {
		return append(out, warn("Projects", "reachable from the network", "LocalSites couldn't check whether dev servers are reachable from the network: "+err.Error(),
			"Check your project's dev server by hand: it should listen on 127.0.0.1 only"))
	}
	for p, name := range ports {
		if open[p] {
			out = append(out, warn("Projects", name+": reachable from the network", fmt.Sprintf("its dev server listens on every network on port %d, not only 127.0.0.1", p),
				"Start it on 127.0.0.1 (for example --host 127.0.0.1, or -p 127.0.0.1:PORT:PORT for Docker)"))
		}
	}
	return out
}

func procCheck(name string, st proc.Status, _ bool) Check {
	if st.Running {
		return ok("Services", name+" running", fmt.Sprintf("pid %d, since %s", st.PID, st.Since.Format("15:04:05")))
	}
	detail := "stopped"
	if st.LastErr != "" {
		detail = st.LastErr
	}
	return fail("Services", name+" running", detail, "Restart services in the app (or: localsites restart); see Logs")
}

// trustCheck tells whether browsers will trust the site certificates.
func (e *Engine) trustCheck() Check {
	if goruntime.GOOS == "linux" && e.Front.Name() == "builtin" {
		if caFileTrusted(e.CA.RootPath()) {
			return ok("Certificates", caName+" trusted", "browsers will show the padlock")
		}
		return fail("Certificates", caName+" trusted", "browsers will warn “Your connection is not private”",
			"Overview → Set up ."+e.Store.Get().Settings.TLD+" domains (or: localsites setup fix domains)")
	}
	if goruntime.GOOS != "darwin" {
		return Check{Area: "Certificates", Name: "Certificate authority trusted", Status: "skip", Detail: "check not available on this OS yet"}
	}
	name, file := caName, e.CA.RootPath()
	if e.Front.Name() == "valet" {
		name, file = "Laravel Valet CA", filepath.Join(e.P.Home, ".config", "valet", "CA", "LaravelValetCASelfSigned.pem")
	}
	if caTrusted(strings.TrimSuffix(name, " CA")) {
		return ok("Certificates", name+" trusted", "browsers will show the padlock")
	}
	if e.Front.Name() == "builtin" {
		return fail("Certificates", name+" trusted", "browsers will warn “Your connection is not private”",
			"Overview → Set up ."+e.Store.Get().Settings.TLD+" domains (or: localsites setup fix domains)")
	}
	return fail("Certificates", name+" trusted", "browsers will warn “Your connection is not private”",
		"sudo security add-trusted-cert -d -r trustRoot -k /Library/Keychains/System.keychain \""+file+"\"")
}

// browserChecks: on Linux each browser keeps its own list of certificates, so say which ones were looked at.
func browserChecks(home, caFile, tld string) (out []Check) {
	certutil, err := exec.LookPath("certutil")
	for _, b := range browserStores(home) {
		if !b.exists() {
			continue
		}
		name := "Certificate in " + b.browser
		switch {
		case err != nil:
			out = append(out, warn("Certificates", name, "can’t be checked without the program certutil",
				"Install libnss3-tools (Ubuntu, Debian) or nss-tools (Fedora)"))
		case b.trusts(certutil, caFile):
			out = append(out, ok("Certificates", name, "trusted"))
		default:
			out = append(out, fail("Certificates", name, b.browser+" will warn “Your connection is not private”",
				"Overview → Set up ."+tld+" domains (or: localsites setup fix domains)"))
		}
	}
	return out
}

// CheckSite tests everything one request to the project touches.
func (e *Engine) CheckSite(folder string) []Check {
	var s *SiteView
	for _, v := range e.Sites() {
		if v.Folder == folder {
			cp := v
			s = &cp
		}
	}
	area := "Project " + folder
	if s == nil {
		return []Check{fail(area, "Project", "no such folder", "")}
	}
	if !s.Enabled {
		return []Check{{Area: area, Name: "Switched on", Status: "skip", Detail: "project is off"}}
	}
	var out []Check
	for _, p := range s.Problems {
		out = append(out, fail(area, "Settings", p, "Fix the project's settings in the app"))
	}

	// DNS
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	addrs, err := net.DefaultResolver.LookupHost(ctx, s.Domain)
	cancel()
	dns := Check{Area: area, Name: "DNS " + s.Domain, MS: time.Since(start).Milliseconds()}
	if err != nil || len(addrs) == 0 {
		dns.Status, dns.Detail, dns.Fix = "fail", "does not resolve", "For Valet: valet start. Built-in: re-run the LocalSites installer (sets up .test DNS)."
	} else if ip := net.ParseIP(addrs[0]); ip == nil || !ip.IsLoopback() {
		dns.Status, dns.Detail, dns.Fix = "fail", "resolves to "+addrs[0]+", not this computer", "Check /etc/hosts and your DNS settings"
	} else {
		dns.Status, dns.Detail = "ok", strings.Join(addrs, ", ")
	}
	out = append(out, dns)

	// PHP pool and database socket
	if s.Runtime == "app" {
		out = append(out, portCheck(area, "Dev server", fmt.Sprintf("127.0.0.1:%d", s.Port)))
	} else if goruntime.GOOS != "windows" { // there PHP only runs while it answers
		out = append(out, socketCheck(area, "PHP "+s.PHP+" pool", e.phpSocks(s.Folder)[0]))
	}
	dbName := "MySQL 8.4"
	if s.DBServer == config.DBMAMP {
		dbName = "MAMP PRO MySQL"
	}
	dbc := socketCheck(area, dbName+" (localhost)", e.mysqlSocketFor(*s))
	// LocalSites MySQL may be asleep (it sleeps when unused) or still starting (right after LocalSites starts it
	// takes a few seconds): wake it and give it time before calling it broken. Checking too early reported a
	// problem that was gone on the next check.
	if m, ok := e.mysqlSvc(); dbc.Status == "fail" && s.DBServer == config.DBLocalSites && ok && m.Initialized() && e.Sup != nil {
		if e.touchMySQL() == nil {
			for deadline := time.Now().Add(15 * time.Second); dbc.Status == "fail" && time.Now().Before(deadline); {
				time.Sleep(250 * time.Millisecond)
				dbc = socketCheck(area, dbName+" (localhost)", e.mysqlSocketFor(*s))
			}
		}
	}
	if s.DBServer == config.DBMAMP {
		dbc = mampFix(dbc)
	}
	if m, ok := e.mysqlSvc(); dbc.Status == "fail" && s.DBServer == config.DBLocalSites && s.Database == "" && (!ok || !m.Initialized()) {
		dbc.Status, dbc.Detail, dbc.Fix = "warn", "not set up yet (only matters if this project uses a database)", "Create a database in Databases, or set MySQL to MAMP PRO"
	}
	out = append(out, dbc)

	// HTTPS through the front door, as a browser would
	if dns.Status == "ok" {
		url := "https://" + s.Domain + "/"
		if p := e.Store.Get().Settings.HTTPSPort; e.Front.Name() == "builtin" && p != 443 {
			url = fmt.Sprintf("https://%s:%d/", s.Domain, p)
		}
		out = append(out, httpsCheck(area, url))
	}
	return out
}

func httpsCheck(area, url string) Check {
	c := Check{Area: area, Name: "HTTPS " + strings.TrimSuffix(strings.TrimPrefix(url, "https://"), "/")}
	get := func(insecure bool) (*http.Response, time.Duration, error) {
		client := &http.Client{Timeout: 15 * time.Second,
			Transport:     &http.Transport{Proxy: nil, TLSClientConfig: &tls.Config{InsecureSkipVerify: insecure}}, //nolint:gosec // second try only, to tell "untrusted" from "down"
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		start := time.Now()
		res, err := client.Get(url)
		return res, time.Since(start), err
	}
	res, took, err := get(false)
	trusted := err == nil
	if err != nil && strings.Contains(err.Error(), "certificate") {
		res, took, err = get(true) // tells "untrusted certificate" apart from "site down"
	}
	c.MS = took.Milliseconds()
	if err != nil {
		c.Status, c.Detail, c.Fix = "fail", shortErr(err), "Check Services in the app; run: localsites doctor"
		return c
	}
	io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
	res.Body.Close()
	c.Detail = fmt.Sprintf("HTTP %d in %d ms", res.StatusCode, c.MS)
	switch {
	case !trusted:
		c.Status, c.Fix = "warn", "Site works but the certificate is not trusted; see Certificates above"
		c.Detail += " (certificate not trusted)"
	case res.StatusCode >= 500:
		c.Status, c.Fix = "fail", "The project's PHP code failed; open Logs → project errors / PHP"
	case res.StatusCode >= 400 && res.StatusCode != 401 && res.StatusCode != 403:
		c.Status, c.Fix = "warn", "Check the project's web root"
	default:
		c.Status = "ok"
		if loc := res.Header.Get("Location"); loc != "" {
			c.Detail += " → " + loc
		}
	}
	return c
}

func socketCheck(area, name, path string) Check {
	start := time.Now()
	conn, err := net.DialTimeout("unix", path, 2*time.Second)
	c := Check{Area: area, Name: name, MS: time.Since(start).Milliseconds()}
	if err != nil {
		c.Status, c.Detail, c.Fix = "fail", "not accepting connections", "Restart services in the app (or: localsites restart)"
		return c
	}
	conn.Close()
	c.Status, c.Detail = "ok", "accepting connections"
	return c
}

// mampFix gives the right advice when MAMP PRO's MySQL is down: LocalSites can't start it, so restarting
// LocalSites won't help. Either start it in MAMP PRO or move the project to LocalSites MySQL.
func mampFix(c Check) Check {
	if c.Status == "fail" {
		c.Fix = "Start MySQL in MAMP PRO, or move the project to LocalSites MySQL: in Import, copy its database, then click Connect"
	}
	return c
}

func portCheck(area, name, addr string) Check {
	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		return fail(area, name, addr+" is not listening", "Restart services in the app (or: localsites restart)")
	}
	conn.Close()
	return ok(area, name, addr)
}

func shortErr(err error) string {
	s := err.Error()
	if i := strings.LastIndex(s, ": "); i > 0 && len(s) > 120 {
		s = s[i+2:]
	}
	return s
}

/* ------------------------------------------------------------ debug bundle */

var secretLine = regexp.MustCompile(`(?i)(password|passwd|pwd|secret|token|key)(\s*[=:]\s*)\S+`)

// DebugBundle zips logs, generated configs and settings (secrets removed) for bug reports.
func (e *Engine) DebugBundle() (string, error) {
	file := filepath.Join(e.P.Backups, "localsites-debug-"+time.Now().Format("20060102-150405")+".zip")
	f, err := os.OpenFile(file, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	defer f.Close()
	redact := e.redactor()
	_, err = e.writeBundle(f, func(s string) string { return secretLine.ReplaceAllString(redact(s), "$1$2[removed]") })
	return file, err
}

// writeBundle writes the debug zip to w, passing every file through clean.
// writeBundle writes the debug bundle and returns the names of the files in it. Left out: secrets,
// keys, dumps, saved database connections (hosts and logins; only a count goes in) and web access
// logs (visitors' addresses and requested URLs). Environment variable values become "(hidden)".
func (e *Engine) writeBundle(w io.Writer, clean func(string) string) ([]string, error) {
	zw := zip.NewWriter(w)
	var names []string
	add := func(name, content string) {
		w, err := zw.Create(name)
		if err == nil {
			_, _ = io.WriteString(w, clean(content))
			names = append(names, name)
		}
	}
	var report strings.Builder
	for _, c := range e.Doctor() {
		fmt.Fprintf(&report, "[%s] %s / %s: %s %s\n", c.Status, c.Area, c.Name, c.Detail, c.Fix)
	}
	add("doctor.txt", report.String())
	add("system.txt", fmt.Sprintf("os=%s arch=%s front_door=%s\n", goruntime.GOOS, goruntime.GOARCH, e.Front.Name()))
	for _, dir := range []string{e.P.Config, e.P.Generated, e.P.Logs, e.P.SiteLogs} {
		entries, _ := os.ReadDir(dir)
		for _, de := range entries {
			n := de.Name()
			if de.IsDir() || strings.Contains(n, "secret") || strings.HasSuffix(n, ".key") || strings.HasSuffix(n, ".sql") || strings.Contains(n, "access") {
				continue
			}
			b, err := os.ReadFile(filepath.Join(dir, n))
			if err != nil {
				continue
			}
			if n == "connections.json" {
				var list []map[string]any
				_ = json.Unmarshal(b, &list)
				add("config/connections.txt", fmt.Sprintf("%d saved connection(s); details left out\n", len(list)))
				continue
			}
			if strings.HasSuffix(n, ".json") {
				var v any
				if json.Unmarshal(b, &v) == nil {
					if out, err := json.MarshalIndent(hideEnvValues(v), "", "  "); err == nil {
						b = out
					}
				}
			}
			if len(b) > 256<<10 { // last 256 KB of big logs
				b = b[len(b)-256<<10:]
			}
			add(filepath.Base(dir)+"/"+de.Name(), string(b))
		}
	}
	return names, zw.Close()
}

// hideEnvValues replaces every "env_vars" value (often API keys) with "(hidden)", keeping the names.
func hideEnvValues(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			if env, ok := x.(map[string]any); ok && k == "env_vars" {
				for ek := range env {
					env[ek] = "(hidden)"
				}
				continue
			}
			t[k] = hideEnvValues(x)
		}
	case []any:
		for i := range t {
			t[i] = hideEnvValues(t[i])
		}
	}
	return v
}

// phpFix is the command in a PHP warning ("… Run: brew reinstall php@7.4"), or the fallback.
func phpFix(w, fallback string) string {
	if _, cmd, ok := strings.Cut(w, "Run: "); ok {
		return cmd
	}
	return fallback
}

// portOwners names the programs listening on the ports, when the system lets us see them: " (httpd)".
func portOwners(ports ...int) string {
	seen, names := map[string]bool{}, []string{}
	for _, p := range ports {
		out, _ := exec.Command("lsof", "-nP", fmt.Sprintf("-iTCP:%d", p), "-sTCP:LISTEN", "-Fc").Output()
		for _, line := range strings.Split(string(out), "\n") {
			if n := strings.TrimPrefix(line, "c"); strings.HasPrefix(line, "c") && n != "" && !seen[n] {
				seen[n] = true
				names = append(names, n)
			}
		}
	}
	if len(names) == 0 {
		return " (for example MAMP PRO’s Apache or Docker)"
	}
	return " (" + strings.Join(names, ", ") + ")"
}

// exposedPorts finds the TCP ports something listens on for other computers (not only 127.0.0.0/8 or ::1).
// A variable so a test can make it fail.
var exposedPorts = func() (map[int]bool, error) {
	if goruntime.GOOS == "linux" {
		return exposedPortsLinux("/proc/net")
	}
	raw, err := exec.Command("/usr/sbin/lsof", "-nP", "-iTCP", "-sTCP:LISTEN", "-Fn").Output()
	var ee *exec.ExitError
	// lsof also exits 1 when nothing listens (it prints nothing then), or after a small problem while still listing the rest
	nothing := errors.As(err, &ee) && ee.ExitCode() == 1 && len(ee.Stderr) == 0
	if err != nil && len(raw) == 0 && !nothing {
		return nil, err
	}
	open := map[int]bool{}
	for _, l := range strings.Split(string(raw), "\n") {
		addr, found := strings.CutPrefix(l, "n")
		if !found {
			continue
		}
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			continue
		}
		var p int
		fmt.Sscan(port, &p)
		if ip := net.ParseIP(host); host == "*" || ip != nil && !ip.IsLoopback() {
			open[p] = true
		}
	}
	return open, nil
}

// exposedPortsLinux reads the kernel's tables: no program and no root needed. IPv6 can be switched off (no tcp6).
func exposedPortsLinux(dir string) (map[int]bool, error) {
	open := map[int]bool{}
	for _, name := range []string{"tcp", "tcp6"} {
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			if name == "tcp6" && errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, err
		}
		got, err := parseProcNetTCP(f)
		f.Close()
		if err != nil {
			return nil, err
		}
		for p := range got {
			open[p] = true
		}
	}
	return open, nil
}

// parseProcNetTCP returns the ports in listening state (0A) on an address that is not loopback.
// Addresses are written as little-endian 32-bit words in hex; lines that don't parse are skipped.
func parseProcNetTCP(r io.Reader) (map[int]bool, error) {
	open := map[int]bool{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 4 || f[3] != "0A" {
			continue
		}
		host, port, ok := strings.Cut(f[1], ":")
		raw, err := hex.DecodeString(host)
		p, perr := strconv.ParseUint(port, 16, 16)
		if !ok || err != nil || perr != nil || len(raw) != 4 && len(raw) != 16 {
			continue
		}
		for i := 0; i+4 <= len(raw); i += 4 {
			raw[i], raw[i+1], raw[i+2], raw[i+3] = raw[i+3], raw[i+2], raw[i+1], raw[i]
		}
		if !net.IP(raw).IsLoopback() {
			open[int(p)] = true
		}
	}
	return open, sc.Err()
}
