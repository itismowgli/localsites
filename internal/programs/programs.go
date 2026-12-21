// Package programs fetches Apache, PHP and MySQL for Windows, which has no Homebrew. Files come only from their
// makers, over HTTPS, and only when the person asks. The exact size and SHA-256 of each file are built in: a file
// that differs is deleted without being unpacked.
package programs

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/localsites/localsites/internal/paths"
)

// Program is one file to fetch.
type Program struct {
	ID      string // what setup calls it: httpd, mysql@8.4, php@8.5
	Title   string
	Why     string
	Maker   string   // who it is downloaded from, shown to the person
	Folder  string   // its folder in Dir
	URLs    []string // tried in order
	Size    int64
	SHA256  string
	Top     string // the folder inside the file that holds the program ("" when there is none)
	Require bool   // projects can't run without it
	OnUse   bool   // offered only when a project is set to this PHP version
}

const phpURL = "https://downloads.php.net/~windows/releases/"

// Catalog is what LocalSites installs on Windows. MySQL publishes no SHA-256: this one is from a file whose
// signature by MySQL (key BCA4 3417 C3B4 85DD 128E C6D4 B7B3 B788 A8D3 785C) was checked on 2026-12-20.
var Catalog = []Program{
	{ID: "httpd", Title: "Apache", Why: "runs PHP projects", Maker: "apachelounge.com", Folder: "apache-2.4.72", Require: true,
		URLs: []string{"https://www.apachelounge.com/download/VS18/binaries/httpd-2.4.72-261209-Win64-VS18.zip"}, Top: "Apache24",
		Size: 14809387, SHA256: "12940ba85884332b3cbf6c0e3b03dd74819087df6bc42032b4105b7d847c61a2"},
	{ID: "mysql@8.4", Title: "MySQL 8.4", Why: "LocalSites’ own database server", Maker: "mysql.com", Folder: "mysql-8.4.13.1",
		URLs: []string{"https://dev.mysql.com/get/Downloads/MySQL-8.4/mysql-8.4.13.1-winx64.zip"}, Top: "mysql-8.4.13.1-winx64",
		Size: 281355352, SHA256: "b96b13299bd0e74deaf543ae77d7aea5dac57bfae24ae30902d8899912a43382"},
	{ID: "php@8.5", Title: "PHP 8.5", Why: "not installed", Maker: "php.net", Folder: "php-8.5.14", Require: true,
		URLs: []string{phpURL + "php-8.5.14-nts-Win32-vs17-x64.zip", phpURL + "archives/php-8.5.14-nts-Win32-vs17-x64.zip"},
		Size: 36383135, SHA256: "4cebe0d74f4945e2713062466d5d7cd32c50868ea38bc5606fe95360d582d8ae"},
	{ID: "php@8.4", Title: "PHP 8.4", Why: "not installed", Maker: "php.net", Folder: "php-8.4.29",
		URLs: []string{phpURL + "php-8.4.29-nts-Win32-vs17-x64.zip", phpURL + "archives/php-8.4.29-nts-Win32-vs17-x64.zip"},
		Size: 35367230, SHA256: "ed349675f2a8d34dd19867285465ee594e24157c4969c1fe7538366892f0eaa6"},
	{ID: "php@8.3", Title: "PHP 8.3", Why: "not installed", Maker: "php.net", Folder: "php-8.3.38", OnUse: true,
		URLs: []string{phpURL + "php-8.3.38-nts-Win32-vs16-x64.zip", phpURL + "archives/php-8.3.38-nts-Win32-vs16-x64.zip"},
		Size: 34232877, SHA256: "609140c75d5a7af995ab350be3f5a0013940b9c36bfb5d7396ce11c94a50ca03"},
	{ID: "php@8.2", Title: "PHP 8.2", Why: "not installed", Maker: "php.net", Folder: "php-8.2.37", OnUse: true,
		URLs: []string{phpURL + "php-8.2.37-nts-Win32-vs16-x64.zip", phpURL + "archives/php-8.2.37-nts-Win32-vs16-x64.zip"},
		Size: 33835100, SHA256: "bd1a97d7330c7d4561a20cd632b8b52241570d63e191015451549062f724d4e7"},
	{ID: "php@8.1", Title: "PHP 8.1", Why: "not installed", Maker: "php.net", Folder: "php-8.1.34", OnUse: true,
		URLs: []string{phpURL + "php-8.1.34-nts-Win32-vs16-x64.zip", phpURL + "archives/php-8.1.34-nts-Win32-vs16-x64.zip"},
		Size: 30822368, SHA256: "9cfe246cb144076c16f5913a3ef88a474c3dd7e60f0f0c8bb95faf68674016cc"},
	{ID: "php@8.0", Title: "PHP 8.0", Why: "not installed · gets no security fixes any more, for local work only", Maker: "php.net", Folder: "php-8.0.30", OnUse: true,
		URLs: []string{phpURL + "php-8.0.30-nts-Win32-vs16-x64.zip", phpURL + "archives/php-8.0.30-nts-Win32-vs16-x64.zip"},
		Size: 26766957, SHA256: "dfb70498ffa2c617f2f655a155564697e3c9cca41709938fd1a5997d1d5b0785"},
	{ID: "php@7.4", Title: "PHP 7.4", Why: "not installed · gets no security fixes any more, for local work only", Maker: "php.net", Folder: "php-7.4.33", OnUse: true,
		URLs: []string{phpURL + "php-7.4.33-nts-Win32-vc15-x64.zip", phpURL + "archives/php-7.4.33-nts-Win32-vc15-x64.zip"},
		Size: 26132214, SHA256: "14ae3250d4447c8ccfc4c45a70d90adfbcd61e728d85f0be56a7ddf8f9c8aace"},
}

// Dir holds the installed programs, inside LocalSites' own folder, which other users of the PC can't open.
func Dir() string { return filepath.Join(paths.Default().Data, "programs") }

// Find lists the installed folders of a kind ("apache", "mysql", "php"), newest first.
func Find(kind string) []string {
	found, _ := filepath.Glob(filepath.Join(Dir(), kind+"-*"))
	sort.Slice(found, func(i, j int) bool { return newer(filepath.Base(found[i]), filepath.Base(found[j])) })
	return found
}

// newer compares "php-8.5.14" and "php-8.5.9" number by number.
func newer(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		if pa[i] != pb[i] {
			if len(pa[i]) != len(pb[i]) {
				return len(pa[i]) > len(pb[i])
			}
			return pa[i] > pb[i]
		}
	}
	return len(pa) > len(pb)
}

// client follows only HTTPS and stays with the maker (dev.mysql.com sends to cdn.mysql.com). The checksum decides
// what is accepted; this is so nobody else learns what is downloaded.
var client = &http.Client{CheckRedirect: func(r *http.Request, via []*http.Request) error {
	if r.URL.Scheme != "https" {
		return errors.New("the download was sent to an address without HTTPS")
	}
	if site(r.URL.Hostname()) != site(via[0].URL.Hostname()) {
		return fmt.Errorf("the download was sent to another site, %s", r.URL.Hostname())
	}
	if len(via) > 5 {
		return errors.New("too many redirects")
	}
	return nil
}}

// site is "mysql.com" for "dev.mysql.com".
func site(host string) string {
	l := strings.Split(host, ".")
	return strings.Join(l[max(0, len(l)-2):], ".")
}

// stalled is how long a download may go without receiving anything.
var stalled = time.Minute

type watched struct {
	io.Reader
	timer *time.Timer
}

func (w watched) Read(b []byte) (int, error) {
	w.timer.Reset(stalled)
	return w.Reader.Read(b)
}

const unfinished = ".new-"

// Install downloads p, checks it and unpacks it. Its folder appears only once everything is in place.
func Install(ctx context.Context, p Program) error {
	dir := Dir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	cut, _ := filepath.Glob(filepath.Join(dir, unfinished+"*")) // left by an install that was cut off
	for _, c := range cut {
		_ = os.RemoveAll(c)
	}
	tmp, err := os.MkdirTemp(dir, unfinished)
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	file := filepath.Join(tmp, "download.zip")
	for _, u := range p.URLs {
		if err = fetch(ctx, u, file, p); err == nil || errors.Is(err, errWrongFile) {
			break
		}
	}
	if err != nil {
		return err
	}
	files := filepath.Join(tmp, "files")
	if err := unpack(file, files, p.Top); err != nil {
		return fmt.Errorf("%s was not installed: %w", p.Title, err)
	}
	target, old := filepath.Join(dir, p.Folder), filepath.Join(tmp, "old")
	if err := move(target, old); err != nil && !errors.Is(err, os.ErrNotExist) { // moved in one go, so never half of it
		return fmt.Errorf("%s is in use, so it was left as it is: %w", p.Title, err)
	}
	if err := move(files, target); err != nil {
		_ = move(old, target)
		return err
	}
	return nil
}

var moveWait = 15 * time.Second

// move renames a folder. Windows doesn't while a file in it is open, and a virus scanner reads new files first.
func move(from, to string) error {
	for end := time.Now().Add(moveWait); ; time.Sleep(250 * time.Millisecond) {
		if err := os.Rename(from, to); err == nil || errors.Is(err, os.ErrNotExist) || time.Now().After(end) {
			return err
		}
	}
}

var errWrongFile = errors.New("the downloaded file isn't the one LocalSites expects, so it was deleted")

// fetch downloads url to file and accepts only exactly p's bytes.
func fetch(ctx context.Context, url, file string, p Program) error {
	if !strings.HasPrefix(url, "https://") {
		return errors.New("LocalSites only downloads over HTTPS")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	timer := time.AfterFunc(stalled, cancel)
	defer timer.Stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("couldn't download %s: %w", p.Title, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("couldn't download %s: %s answered %s", p.Title, p.Maker, res.Status)
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(watched{res.Body, timer}, p.Size+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("couldn't download %s: %w", p.Title, err)
	}
	if n != p.Size || hex.EncodeToString(h.Sum(nil)) != p.SHA256 {
		_ = os.Remove(file)
		return fmt.Errorf("%s: %w", p.Title, errWrongFile)
	}
	return nil
}

// unpack writes the files under top into dir. os.Root keeps every one of them inside dir.
func unpack(file, dir, top string) error {
	z, err := zip.OpenReader(file)
	if err != nil {
		return err
	}
	defer z.Close()
	for _, e := range z.File { // all of them first, so a bad archive writes nothing
		if strings.ContainsAny(e.Name, `\:`) || !filepath.IsLocal(filepath.FromSlash(e.Name)) || !e.Mode().IsDir() && !e.Mode().IsRegular() {
			return fmt.Errorf("its archive holds an unsafe file name: %q", e.Name)
		}
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	count := 0
	for _, e := range z.File {
		name := e.Name
		if top != "" {
			var in bool
			if name, in = strings.CutPrefix(name, top+"/"); !in || name == "" {
				continue
			}
		}
		switch strings.ToLower(filepath.Ext(name)) {
		case ".pdb", ".lib": // only for people who develop the program itself; most of MySQL's 1.2 GB
			continue
		}
		name = filepath.FromSlash(name)
		if e.Mode().IsDir() {
			if err := root.MkdirAll(name, 0o700); err != nil {
				return err
			}
			continue
		}
		if err := writeFile(root, name, e); err != nil {
			return err
		}
		count++
	}
	if count == 0 {
		return errors.New("its archive is empty")
	}
	return nil
}

func writeFile(root *os.Root, name string, e *zip.File) error {
	if err := root.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		return err
	}
	r, err := e.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, r)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
