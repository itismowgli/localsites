package engine

import (
	"bytes"
	"context"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"strconv"
	"strings"
)

// Setting up .test domains for the built-in front door (no Laravel Valet). Three things, done once with
// one password prompt:
//
//	                 macOS                                   Linux
//	.test names      /etc/resolver/<tld>                     systemd-resolved drop-in (resolved.conf.d)
//	certificate      System keychain (or the login keychain) system store + Chrome/Firefox NSS stores
//	ports 80, 443    nothing needed (frontdoor.listenLocal)  net.ipv4.ip_unprivileged_port_start=80
//
// The LocalSites certificate authority can only sign .<tld> names, so trusting it can't be used to fake
// other websites.

const caName = "LocalSites Development CA"

var validTLD = regexp.MustCompile(`^[a-z]{2,20}$`)

// domainsState is what the domains step depends on, so tests can build it without touching the system.
type domainsState struct {
	need     bool // the built-in front door serves the domains (no Valet) on a supported system
	goos     string
	resolver bool // the system sends .<tld> lookups to LocalSites
	trusted  bool // browsers trust the LocalSites CA
	ports    bool // LocalSites may listen on the HTTP and HTTPS ports
	tld      string
	dnsPort  int
	lowPort  int // the lower of the HTTP and HTTPS ports
	caFile   string
}

// domainsStep is the system change of the domains item.
type domainsStep struct {
	goos     string
	resolver bool
	trust    bool
	ports    bool
	tld      string
	dnsPort  int
	lowPort  int
	caFile   string
}

// Where each system keeps the settings (tests change them).
var (
	resolverDir   = "/etc/resolver"                                // macOS
	resolvedDrop  = "/etc/systemd/resolved.conf.d/localsites.conf" // Linux
	caAnchors     = []string{"/usr/local/share/ca-certificates/localsites-ca.crt", "/etc/pki/ca-trust/source/anchors/localsites-ca.crt"}
	portStartFile = "/proc/sys/net/ipv4/ip_unprivileged_port_start"
)

func resolverContent(port int) string {
	return fmt.Sprintf("# Added by LocalSites: send .test lookups to its DNS server\nnameserver 127.0.0.1\nport %d\n", port)
}

func resolvedContent(tld string, port int) string {
	return fmt.Sprintf("# Added by LocalSites: send .%s lookups to its DNS server\n[Resolve]\nDNS=127.0.0.1:%d\nDomains=~%s\n", tld, port, tld)
}

// resolverOK reports whether the system sends .<tld> lookups to LocalSites' DNS port.
func resolverOK(goos, tld string, port int) bool {
	if goos == "linux" {
		b, err := os.ReadFile(resolvedDrop)
		return err == nil && strings.Contains(string(b), fmt.Sprintf("DNS=127.0.0.1:%d\n", port)) && strings.Contains(string(b), "Domains=~"+tld+"\n")
	}
	b, err := os.ReadFile(filepath.Join(resolverDir, tld))
	if err != nil {
		return false
	}
	ns, p := false, 53
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && f[0] == "nameserver" && f[1] == "127.0.0.1" {
			ns = true
		}
		if len(f) == 2 && f[0] == "port" {
			p, _ = strconv.Atoi(f[1])
		}
	}
	return ns && p == port
}

// portsOK: on Linux, programs need net.ipv4.ip_unprivileged_port_start at or below the port (macOS: always).
func portsOK(goos string, low int) bool {
	if goos != "linux" || low >= 1024 {
		return true
	}
	b, err := os.ReadFile(portStartFile)
	if err != nil {
		return false
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	return err == nil && n <= low
}

// caTrusted asks macOS whether the CA is trusted, system-wide or for this user (replaced in tests).
var caTrusted = func(name string) bool {
	if goruntime.GOOS != "darwin" {
		return false
	}
	for _, args := range [][]string{{"dump-trust-settings", "-d"}, {"dump-trust-settings"}} {
		out, _ := exec.Command("/usr/bin/security", args...).CombinedOutput()
		if strings.Contains(string(out), name) {
			return true
		}
	}
	return false
}

// caFileTrusted: on Linux, the CA file is in the system's trust anchors.
func caFileTrusted(caFile string) bool {
	want, err := os.ReadFile(caFile)
	if err != nil {
		return false
	}
	for _, a := range caAnchors {
		if got, err := os.ReadFile(a); err == nil && bytes.Equal(bytes.TrimSpace(got), bytes.TrimSpace(want)) {
			return true
		}
	}
	return false
}

func (e *Engine) domainsState() domainsState {
	s := e.Store.Get().Settings
	d := domainsState{goos: goruntime.GOOS, tld: s.TLD, dnsPort: s.DNSPort, lowPort: min(s.HTTPPort, s.HTTPSPort)}
	if e.CA != nil {
		d.caFile = e.CA.RootPath()
	}
	if (d.goos != "darwin" && d.goos != "linux") || e.Front == nil || e.CA == nil || e.Front.Name() != "builtin" || !validTLD.MatchString(s.TLD) {
		return d
	}
	d.need = true
	d.resolver = resolverOK(d.goos, s.TLD, s.DNSPort)
	d.ports = portsOK(d.goos, d.lowPort)
	if d.goos == "linux" {
		d.trusted = caFileTrusted(d.caFile) && len(browsersMissingCA(e.P.Home, d.caFile)) == 0
	} else {
		d.trusted = caTrusted(caName)
	}
	return d
}

// domainsItem is the Setup item, or nothing when everything is in place.
func domainsItem(d domainsState) (planItem, bool) {
	if d.goos == "" {
		d.goos = "darwin"
	}
	if !d.need || (d.resolver && d.trusted && (d.ports || d.goos != "linux")) {
		return planItem{}, false
	}
	st := domainsStep{goos: d.goos, resolver: !d.resolver, trust: !d.trusted, ports: d.goos == "linux" && !d.ports,
		tld: d.tld, dnsPort: d.dnsPort, lowPort: d.lowPort, caFile: d.caFile}
	var why, labels []string
	if !d.resolver {
		why = append(why, "."+d.tld+" addresses don’t open yet")
		if d.goos == "linux" {
			labels = append(labels, fmt.Sprintf("send .%s addresses to LocalSites (writes %s)", d.tld, resolvedDrop))
		} else {
			labels = append(labels, fmt.Sprintf("send .%s addresses to LocalSites (writes %s/%s)", d.tld, resolverDir, d.tld))
		}
	}
	if st.ports {
		why = append(why, "LocalSites can’t use the web ports 80 and 443 yet")
		labels = append(labels, "let programs use ports from 80 up (net.ipv4.ip_unprivileged_port_start)")
	}
	if !d.trusted {
		why = append(why, "browsers would warn “Your connection is not private”")
		labels = append(labels, "trust the LocalSites certificate (it can only be used for ."+d.tld+" addresses)")
	}
	it := planItem{SetupItem: SetupItem{ID: "domains", Title: "." + d.tld + " domains and HTTPS", Why: strings.Join(why, "; "),
		Kind: "system", Required: true, Password: true}}
	it.steps = []step{{label: strings.Join(labels, ", then "), domains: &st}}
	return it, true
}

// The scripts get the contents of the files, not their paths: root must not read a file that another program of
// this person could swap while the password prompt is open.
const macDomainsScript = `set -e
if [ "$4" = 1 ]; then
  mkdir -p /etc/resolver
  printf %s "$1" > "/etc/resolver/$2"
  chmod 0644 "/etc/resolver/$2"
  killall -HUP mDNSResponder 2>/dev/null || true
fi
if [ "$5" = 1 ]; then
  crt=$(mktemp)
  printf %s "$3" > "$crt"
  if security add-trusted-cert -d -r trustRoot -k /Library/Keychains/System.keychain "$crt"; then echo TRUSTED; else echo TRUST-FAILED; fi
  rm -f "$crt"
fi`

const linuxDomainsScript = `set -e
if [ "$3" = 1 ]; then
  mkdir -p /etc/systemd/resolved.conf.d
  printf %s "$1" > /etc/systemd/resolved.conf.d/localsites.conf
  chmod 0644 /etc/systemd/resolved.conf.d/localsites.conf
  systemctl restart systemd-resolved 2>/dev/null || echo RESOLVED-FAILED
fi
if [ "$4" = 1 ]; then
  if [ -d /usr/local/share/ca-certificates ] && command -v update-ca-certificates >/dev/null 2>&1; then
    printf %s "$2" > /usr/local/share/ca-certificates/localsites-ca.crt
    chmod 0644 /usr/local/share/ca-certificates/localsites-ca.crt
    update-ca-certificates >/dev/null
  elif [ -d /etc/pki/ca-trust/source/anchors ]; then
    printf %s "$2" > /etc/pki/ca-trust/source/anchors/localsites-ca.crt
    chmod 0644 /etc/pki/ca-trust/source/anchors/localsites-ca.crt
    update-ca-trust
  fi
  command -v certutil >/dev/null 2>&1 || (command -v apt-get >/dev/null 2>&1 && apt-get install -y -q libnss3-tools >/dev/null) || (command -v dnf >/dev/null 2>&1 && dnf install -y -q nss-tools >/dev/null) || true
  echo TRUSTED
fi
if [ "$5" = 1 ]; then
  printf '# Added by LocalSites: let programs listen on the web ports 80 and 443\nnet.ipv4.ip_unprivileged_port_start=%s\n' "$6" > /etc/sysctl.d/60-localsites.conf
  sysctl -q -w "net.ipv4.ip_unprivileged_port_start=$6"
fi`

// domainsCommand is the script and its arguments for one system (tested without running it).
func domainsCommand(st domainsStep, lookups, cert string) (script string, args []string) {
	flag := func(b bool) string {
		if b {
			return "1"
		}
		return "0"
	}
	if st.goos == "linux" {
		return linuxDomainsScript, []string{lookups, cert, flag(st.resolver), flag(st.trust), flag(st.ports), strconv.Itoa(st.lowPort)}
	}
	return macDomainsScript, []string{lookups, st.tld, cert, flag(st.resolver), flag(st.trust)}
}

// setupDomains makes the system changes with one password prompt (replaced in tests).
var setupDomains = func(ctx context.Context, st domainsStep) error {
	if st.goos != goruntime.GOOS || (st.goos != "darwin" && st.goos != "linux") {
		return errors.New("setting up domains isn't supported on this system yet")
	}
	if !validTLD.MatchString(st.tld) || st.dnsPort < 1024 || st.dnsPort > 65535 || st.lowPort < 1 || st.lowPort > 65535 {
		return errors.New("invalid domain settings")
	}
	cert, err := os.ReadFile(st.caFile)
	if err != nil {
		return err
	}
	content := resolverContent(st.dnsPort)
	if st.goos == "linux" {
		content = resolvedContent(st.tld, st.dnsPort)
	}
	script, args := domainsCommand(st, content, string(cert))
	out, err := runAdmin(ctx, "LocalSites needs your password once to set up ."+st.tld+" addresses and HTTPS for your projects.", script, args...)
	if err != nil {
		return fmt.Errorf("couldn't set up domains: %v", err)
	}
	if st.goos == "linux" {
		var errs []error
		if strings.Contains(out, "RESOLVED-FAILED") {
			errs = append(errs, fmt.Errorf(".%s addresses won't open yet: the name service systemd-resolved didn't restart. See: systemctl status systemd-resolved", st.tld))
		}
		if st.trust { // Chrome, Chromium and Firefox keep their own lists (no password needed)
			home, _ := os.UserHomeDir()
			errs = append(errs, trustInBrowsers(ctx, home, st.caFile))
		}
		return errors.Join(errs...)
	}
	if st.trust && st.goos == "darwin" && !strings.Contains(out, "TRUSTED") {
		// Some macOS versions only allow trust changes that the person confirms in their own dialog:
		// trust it for this user instead (macOS asks for the password itself).
		home, _ := os.UserHomeDir()
		if err := trustForUser(ctx, home, st.caFile); err != nil {
			return fmt.Errorf("the .%s addresses work, but the certificate isn't trusted yet: %w", st.tld, err)
		}
	}
	return nil
}

// trustForUser trusts the CA for this person only; macOS asks in its own window (replaced in tests).
var trustForUser = func(ctx context.Context, home, caFile string) error {
	kc := filepath.Join(home, "Library", "Keychains", "login.keychain-db")
	if o, err := exec.CommandContext(ctx, "/usr/bin/security", "add-trusted-cert", "-r", "trustRoot", "-k", kc, caFile).CombinedOutput(); err != nil {
		return errors.New(strings.TrimSpace(string(o)))
	}
	return nil
}

// browserStore is a certificate database a browser on Linux keeps for itself.
type browserStore struct{ browser, dir string }

func (b browserStore) exists() bool { return exists(filepath.Join(b.dir, "cert9.db")) }

// browserStores are the person's browser certificate stores: the one Chrome and Chromium share, Chromium's own
// when it is a Snap, and each Firefox profile (also the Snap and Flatpak ones).
func browserStores(home string) []browserStore {
	stores := []browserStore{{"Chrome and Chromium", chromeStore(home)}}
	if snap := filepath.Join(home, "snap", "chromium", "current"); exists(snap) {
		stores = append(stores, browserStore{"Chromium (Snap)", chromeStore(snap)})
	}
	for _, f := range []struct{ browser, pattern string }{
		{"Firefox", ".mozilla/firefox/*"},
		{"Firefox", ".config/mozilla/firefox/*"},
		{"Firefox (Snap)", "snap/firefox/common/.mozilla/firefox/*"},
		{"Firefox (Flatpak)", ".var/app/org.mozilla.firefox/.mozilla/firefox/*"},
	} {
		matches, _ := filepath.Glob(filepath.Join(home, f.pattern))
		for _, m := range matches {
			if b := (browserStore{f.browser, m}); b.exists() {
				stores = append(stores, b)
			}
		}
	}
	return stores
}

// chromeStore: since version 146 Chromium keeps certificates in .local/share/pki, but still prefers .pki when
// that exists. So never make the old one next to the new one: it would hide the person's own certificates.
func chromeStore(home string) string {
	old, now := filepath.Join(home, ".pki", "nssdb"), filepath.Join(home, ".local", "share", "pki", "nssdb")
	if !isDir(old) && exists(filepath.Join(now, "cert9.db")) { // Chromium looks for the folder, not for a file in it
		return now
	}
	return old // every version reads this one
}

// trusts reports whether the store holds this very CA (an older LocalSites CA has the same name).
func (b browserStore) trusts(certutil, caFile string) bool {
	want, err := os.ReadFile(caFile)
	if err != nil {
		return false
	}
	got, err := exec.Command(certutil, "-L", "-d", "sql:"+b.dir, "-n", caName, "-a").Output()
	w, _ := pem.Decode(want)
	g, _ := pem.Decode(got)
	return err == nil && w != nil && g != nil && bytes.Equal(w.Bytes, g.Bytes)
}

// browsersMissingCA are the browsers with a store that lacks the CA; none when certutil isn't there to ask.
func browsersMissingCA(home, caFile string) (missing []string) {
	certutil, err := exec.LookPath("certutil")
	if err != nil {
		return nil
	}
	for _, b := range browserStores(home) {
		if b.exists() && !b.trusts(certutil, caFile) {
			missing = append(missing, b.browser)
		}
	}
	return missing
}

// trustInBrowsers adds the CA to the browsers' own stores with certutil (from libnss3-tools / nss-tools).
func trustInBrowsers(ctx context.Context, home, caFile string) error {
	certutil, err := exec.LookPath("certutil")
	if err != nil {
		return errors.New("Chrome and Firefox will still warn about the certificate, because the program certutil is missing. Install libnss3-tools (Ubuntu, Debian) or nss-tools (Fedora), then set up domains again")
	}
	var failed []string
	for _, b := range browserStores(home) {
		if !b.exists() {
			if err := os.MkdirAll(b.dir, 0o700); err != nil {
				failed = append(failed, b.browser)
				continue
			}
			_ = exec.CommandContext(ctx, certutil, "-N", "--empty-password", "-d", "sql:"+b.dir).Run()
		}
		if b.trusts(certutil, caFile) {
			continue
		}
		_ = exec.CommandContext(ctx, certutil, "-D", "-d", "sql:"+b.dir, "-n", caName).Run() // an older LocalSites CA
		if exec.CommandContext(ctx, certutil, "-A", "-d", "sql:"+b.dir, "-t", "C,,", "-n", caName, "-i", caFile).Run() != nil {
			failed = append(failed, b.browser)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("the certificate couldn't be added to %s: close the browser, then set up domains again", strings.Join(failed, ", "))
	}
	return nil
}
