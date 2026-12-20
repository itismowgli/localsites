package programs

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func archive(t *testing.T, names ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, n := range names {
		w, err := z.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte("content of " + n))
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// serve offers body at /good.zip, and returns the program that expects exactly those bytes.
func serve(t *testing.T, body []byte) (Program, *http.ServeMux, string) {
	t.Helper()
	t.Setenv("LOCALSITES_HOME", t.TempDir())
	mux := http.NewServeMux()
	s := httptest.NewTLSServer(mux)
	t.Cleanup(s.Close)
	was := client.Transport
	client.Transport = s.Client().Transport
	t.Cleanup(func() { client.Transport = was })
	mux.HandleFunc("/good.zip", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(body) })
	sum := sha256.Sum256(body)
	return Program{Title: "Apache", Maker: "test", Folder: "apache-1.2.3", Top: "Apache24", URLs: []string{s.URL + "/good.zip"},
		Size: int64(len(body)), SHA256: hex.EncodeToString(sum[:])}, mux, s.URL
}

// left lists every file under LocalSites' folder.
func left(t *testing.T) (out []string) {
	t.Helper()
	home := os.Getenv("LOCALSITES_HOME")
	_ = filepath.WalkDir(filepath.Dir(home), func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(home, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	return out
}

func TestInstall(t *testing.T) {
	p, mux, url := serve(t, archive(t, "ReadMe.txt", "Apache24/bin/httpd.exe", "Apache24/bin/httpd.pdb", "Apache24/conf/mime.types"))
	if err := os.MkdirAll(filepath.Join(Dir(), unfinished+"cut-off", "files"), 0o700); err != nil {
		t.Fatal(err)
	}
	mux.HandleFunc("/moved.zip", http.NotFound) // the maker moved it: the next address is tried
	p.URLs = append([]string{url + "/moved.zip"}, p.URLs...)
	for range 2 { // again over itself
		if err := Install(context.Background(), p); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Join(left(t), " "); got != "programs/apache-1.2.3/bin/httpd.exe programs/apache-1.2.3/conf/mime.types" {
		t.Fatalf("files: %s", got)
	}
	if entries, _ := os.ReadDir(Dir()); len(entries) != 1 {
		t.Fatalf("an unfinished install was left: %v", entries)
	}
	if b, _ := os.ReadFile(filepath.Join(Find("apache")[0], "bin", "httpd.exe")); string(b) != "content of Apache24/bin/httpd.exe" {
		t.Fatalf("content: %q", b)
	}
}

func TestInstallRefusesWhatItDoesNotExpect(t *testing.T) {
	was := stalled
	stalled = 300 * time.Millisecond
	defer func() { stalled = was }()
	good := archive(t, "Apache24/bin/httpd.exe")
	changed := append([]byte(nil), good...)
	changed[len(changed)/2] ^= 1
	for name, answer := range map[string]http.HandlerFunc{
		"changed": func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(changed) },
		"cut off": func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(good[:len(good)-10]) },
		"longer":  func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(append(append([]byte(nil), good...), 0)) },
		"broken connection": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "100000")
			_, _ = w.Write(good)
		},
		"no HTTPS": func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "http://127.0.0.1:1/good.zip", http.StatusFound)
		},
		"another site": func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://example.invalid/good.zip", http.StatusFound)
		},
		"stalled": func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(good[:10])
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		},
		"a web page": func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("<html>please log in")) },
	} {
		t.Run(name, func(t *testing.T) {
			p, mux, url := serve(t, good)
			mux.HandleFunc("/bad.zip", answer)
			p.URLs = []string{url + "/bad.zip"}
			err := Install(context.Background(), p)
			if err == nil || len(left(t)) > 0 || len(Find("apache")) > 0 {
				t.Fatalf("error %v, files left %v", err, left(t))
			}
			if name == "another site" && !strings.Contains(err.Error(), "sent to another site") {
				t.Fatal(err)
			}
			if name == "no HTTPS" && !strings.Contains(err.Error(), "without HTTPS") {
				t.Fatal(err)
			}
		})
	}
	p, _, _ := serve(t, good)
	p.URLs = []string{"http://127.0.0.1:1/good.zip"}
	if err := Install(context.Background(), p); err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatal(err)
	}
}

// Even a file with the right checksum can't write outside its own folder.
func TestInstallStaysInItsFolder(t *testing.T) {
	for _, name := range []string{"../evil", "Apache24/../../../evil", "/evil", `..\evil`, `Apache24\..\..\evil`, "C:evil", "C:/evil", "Apache24/a.txt:hidden"} {
		p, _, _ := serve(t, archive(t, "Apache24/bin/httpd.exe", name))
		if err := Install(context.Background(), p); err == nil || len(left(t)) > 0 {
			t.Errorf("%s: error %v, files %v", name, err, left(t))
		}
	}
	var b bytes.Buffer // a link out of the folder
	z := zip.NewWriter(&b)
	h := &zip.FileHeader{Name: "Apache24/bin"}
	h.SetMode(fs.ModeSymlink | 0o777)
	w, _ := z.CreateHeader(h)
	_, _ = w.Write([]byte("/tmp"))
	_ = z.Close()
	p, _, _ := serve(t, b.Bytes())
	if err := Install(context.Background(), p); err == nil || len(left(t)) > 0 {
		t.Errorf("link: error %v, files %v", err, left(t))
	}
}

// Windows doesn't let go of a program that is running: the old one must then stay whole.
func TestInstallLeavesAProgramInUse(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows locks files that are in use")
	}
	was := moveWait
	moveWait = 300 * time.Millisecond
	defer func() { moveWait = was }()
	p, _, _ := serve(t, archive(t, "Apache24/a.txt", "Apache24/bin/httpd.exe", "Apache24/z.txt"))
	if err := Install(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(filepath.Join(Find("apache")[0], "bin", "httpd.exe"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := Install(context.Background(), p); err == nil || !strings.Contains(err.Error(), "in use") || len(left(t)) != 3 {
		t.Fatalf("error %v, files %v", err, left(t))
	}
}

func TestCatalog(t *testing.T) {
	for _, p := range Catalog {
		if len(p.SHA256) != 64 || p.Size == 0 || len(p.URLs) == 0 {
			t.Errorf("%s is incomplete", p.ID)
		}
		for _, u := range p.URLs {
			if !strings.HasPrefix(u, "https://") {
				t.Errorf("%s: %s", p.ID, u)
			}
		}
	}
	if !newer("php-8.5.14", "php-8.5.9") || newer("php-8.4.29", "php-8.5.1") || !newer("mysql-8.4.13.1", "mysql-8.4.13") {
		t.Error("versions are compared wrongly")
	}
}

func TestVCProblem(t *testing.T) {
	for have, ok := range map[[3]uint64]bool{{}: false, {14, 44, 99999}: false, {14, 52, 37028}: false, {14, 52, 37029}: true, {14, 60, 0}: true, {15, 0, 0}: true} {
		if err := vcProblem(have); (err == nil) != ok {
			t.Errorf("%v: %v", have, err)
		}
	}
}
