// Package secrets stores passwords in the system's keychain: the macOS Keychain, Windows Credential
// Manager, or the Secret Service keyring on Linux desktops (GNOME Keyring, KWallet). Without one, an
// owner-only file is used.
package secrets

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
)

const service = "LocalSites"

// maxKeychainValue keeps a value within what `security -i` reads as one line.
const maxKeychainValue = 2000

var (
	ErrNotFound = errors.New("secret not found")
	keyRe       = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
)

// Store reads and writes named secrets.
type Store interface {
	Get(key string) (string, error)
	Set(key, value string) error
	Delete(key string) error
}

// Keychain is the macOS login keychain, whatever LOCALSITES_SECRETS says (for keys that must never
// land in a file, like the release signing key).
func Keychain() (Store, error) {
	if runtime.GOOS != "darwin" {
		return nil, errors.New("the macOS keychain is needed")
	}
	if _, err := exec.LookPath("/usr/bin/security"); err != nil {
		return nil, errors.New("the macOS keychain is needed")
	}
	return keychain{}, nil
}

// New returns the best store for this platform. fallbackDir is used when no keychain exists.
func New(fallbackDir string) Store {
	// LOCALSITES_SECRETS=file forces the file store (tests, headless machines). On the Mac only for a sandbox:
	// a program that starts the app with it must not get the person's passwords written to a plain file.
	if runtime.GOOS == "darwin" && (os.Getenv("LOCALSITES_SECRETS") != "file" || os.Getenv("LOCALSITES_HOME") == "") {
		if _, err := exec.LookPath("/usr/bin/security"); err == nil {
			return macStore(fallbackDir)
		}
	}
	file := &fileStore{file: filepath.Join(fallbackDir, "secrets.json")}
	if runtime.GOOS == "linux" && os.Getenv("LOCALSITES_SECRETS") != "file" {
		return &linuxStore{file: file, ssOpen: openKeyring}
	}
	if runtime.GOOS == "windows" && os.Getenv("LOCALSITES_SECRETS") != "file" {
		return newWinStore(file)
	}
	return file
}

// Generate returns a random password using letters and digits only (safe in .env files and shells).
func Generate(n int) string {
	const chars = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"
	b := make([]byte, n)
	for i := range b {
		x, _ := rand.Int(rand.Reader, big.NewInt(int64(len(chars))))
		b[i] = chars[x.Int64()]
	}
	return string(b)
}

/* ------------------------------------------------------------- macOS Keychain */

// keychain is the macOS keychain through /usr/bin/security. Items it makes trust that tool, so any
// program running as the user can read them silently: the native store replaces it for signed builds.
type keychain struct{ path string } // path: a keychain file, only set by tests

// secExitNotFound is the exit code of `security` for errSecItemNotFound.
const secExitNotFound = 44

func (k keychain) file() []string {
	if k.path == "" {
		return nil
	}
	return []string{k.path}
}

func notFoundExit(err error) bool {
	var ee *exec.ExitError
	return errors.As(err, &ee) && ee.ExitCode() == secExitNotFound
}

func (k keychain) Get(key string) (string, error) {
	if !keyRe.MatchString(key) {
		return "", fmt.Errorf("invalid secret name %q", key)
	}
	args := append([]string{"find-generic-password", "-s", service, "-a", key, "-w"}, k.file()...)
	out, err := exec.Command("/usr/bin/security", args...).Output()
	if notFoundExit(err) {
		return "", ErrNotFound
	}
	if err != nil { // not "missing": callers must not make a new password over an item they just couldn't read
		return "", fmt.Errorf("keychain: couldn't read %s (%v)", key, err)
	}
	return strings.TrimRight(string(out), "\n"), nil
}

// Set uses `security -i` and sends the command on stdin, so the value never shows in `ps`.
func (k keychain) Set(key, value string) error {
	if !keyRe.MatchString(key) {
		return fmt.Errorf("invalid secret name %q", key)
	}
	if strings.ContainsAny(value, "\"\\\n'") {
		return errors.New("secret contains characters the keychain tool cannot take safely")
	}
	// security -i reads one command line of limited length; a longer value would be cut off
	if len(value) > maxKeychainValue {
		return fmt.Errorf("secret is too long for the keychain tool (%d characters, at most %d)", len(value), maxKeychainValue)
	}
	line := fmt.Sprintf("add-generic-password -U -s %s -a %s -l \"LocalSites %s\" -w \"%s\"", service, key, key, value)
	if k.path != "" {
		line += fmt.Sprintf(" \"%s\"", k.path)
	}
	cmd := exec.Command("/usr/bin/security", "-i")
	cmd.Stdin = strings.NewReader(line + "\n")
	// The tool's output can repeat the command, value included: never pass it on
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("keychain: couldn't save %s (%v)", key, err)
	}
	return nil
}

// Delete succeeds when the item is gone, including when it never existed.
func (k keychain) Delete(key string) error {
	if !keyRe.MatchString(key) {
		return fmt.Errorf("invalid secret name %q", key)
	}
	args := append([]string{"delete-generic-password", "-s", service, "-a", key}, k.file()...)
	if err := exec.Command("/usr/bin/security", args...).Run(); err != nil && !notFoundExit(err) {
		return fmt.Errorf("keychain: couldn't delete %s (%v)", key, err)
	}
	return nil
}

/* ------------------------------------------------------------ file fallback */

type fileStore struct {
	mu   sync.Mutex
	file string
}

func (f *fileStore) load() (map[string]string, error) {
	m := map[string]string{}
	b, err := os.ReadFile(f.file)
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	return m, json.Unmarshal(b, &m)
}

func (f *fileStore) save(m map[string]string) error {
	b, _ := json.MarshalIndent(m, "", "  ")
	tmp := f.file + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, f.file)
}

func (f *fileStore) Get(key string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m, err := f.load()
	if err != nil {
		return "", err
	}
	v, ok := m[key]
	if !ok {
		return "", ErrNotFound
	}
	return v, nil
}

func (f *fileStore) Set(key, value string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	m, err := f.load()
	if err != nil {
		return err
	}
	m[key] = value
	return f.save(m)
}

func (f *fileStore) Delete(key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	m, err := f.load()
	if err != nil {
		return err
	}
	delete(m, key)
	return f.save(m)
}

// GetOrCreate returns the saved secret, or saves and returns gen() when there is none. Only ErrNotFound
// counts as "none": a refused, locked or failed read is returned as an error, never answered with a new
// password (which would lock the person out of whatever the old one protects).
func GetOrCreate(s Store, key string, gen func() string) (string, error) {
	v, err := s.Get(key)
	if err == nil {
		return v, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return "", err
	}
	v = gen()
	if err := s.Set(key, v); err != nil {
		return "", err
	}
	return v, nil
}
