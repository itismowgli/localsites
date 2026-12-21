package engine

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/localsites/localsites/internal/programs"
	"github.com/localsites/localsites/internal/runtime"
)

// TestRealPrograms installs the makers' own Apache, PHP and MySQL the way "localsites setup fix" does, then starts
// and stops them. It downloads about 370 MB, so it only runs when asked to. It leaves its data in LOCALSITES_HOME,
// where tests/windows/second-user.ps1 then tries to read it as another user.
func TestRealPrograms(t *testing.T) {
	if os.Getenv("LOCALSITES_TEST_PROGRAMS") != "1" {
		t.Skip("set LOCALSITES_TEST_PROGRAMS=1 to download the real programs")
	}
	e, err := New()
	if err != nil {
		t.Fatal(err)
	}
	defer e.Sup.StopAll(5 * time.Second)
	if v := e.Setup(); len(v.Items) != 4 { // Apache, MySQL, PHP 8.5 and 8.4: older PHP waits for a project that uses it
		t.Fatalf("before: %+v", v.Items)
	}
	e.Apply()
	if _, err := os.Stat(programs.Dir()); !os.IsNotExist(err) {
		t.Fatal("something was fetched before anyone asked")
	}

	began := time.Now()
	if _, err := e.RunSetup(nil); err != nil {
		t.Fatal(err)
	}
	for e.Setup().Running {
		if time.Since(began) > 10*time.Minute {
			t.Fatal("still at: ", e.Setup().Step)
		}
		time.Sleep(200 * time.Millisecond)
	}
	if v := e.Setup(); len(v.Items) != 0 {
		log, _ := os.ReadFile(v.Log)
		t.Fatalf("not installed: %+v, results %v\n%s", v.Items, v.Results, log)
	}
	t.Logf("installed in %v, %d MB", time.Since(began).Round(time.Second), size(programs.Dir())>>20)
	for _, v := range []string{"8.4", "8.5"} {
		p, ok := runtime.FindPHP(v)
		out, err := exec.Command(p.CLI, "-n", "-r", "echo PHP_VERSION;").Output()
		if !ok || err != nil || !strings.HasPrefix(string(out), v+".") || p.Warning != "" {
			t.Errorf("PHP %s: %+v %s %v", v, p, out, err)
		}
	}

	page := func() (string, error) {
		c := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
		r, err := c.Get(fmt.Sprintf("https://127.0.0.1:%d/", e.Store.Get().Settings.ApachePort))
		if err != nil {
			return "", err
		}
		defer r.Body.Close()
		b, err := io.ReadAll(r.Body)
		return string(b), err
	}
	body := ""
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end) && !strings.Contains(body, "No site here"); time.Sleep(200 * time.Millisecond) {
		body, err = page()
	}
	if !strings.Contains(body, "No site here") {
		t.Errorf("Apache over HTTPS: %q %v\n%s", body, err, tailOf(filepath.Join(e.P.Logs, "apache-stdout.log")))
	}
	pid := e.Sup.Status(procApache).PID
	began = time.Now()
	e.Sup.Stop(procApache, 20*time.Second)
	t.Logf("Apache stopped in %v", time.Since(began).Round(time.Millisecond))
	if log := tailOf(filepath.Join(e.P.Logs, "apache-error.log")); !strings.Contains(log, "Parent: Received shutdown signal") || strings.Contains(log, "restart signal") || time.Since(began) > 15*time.Second {
		t.Errorf("Apache (%d) didn't stop by itself:\n%s", pid, log)
	}

	mysqlLog := filepath.Join(e.P.Logs, "mysql-error.log")
	ctx := context.Background()
	for round := range 3 {
		if err := e.EnsureMySQL(); err != nil {
			t.Fatalf("MySQL, start %d: %v\n%s", round, err, tailOf(mysqlLog))
		}
		db, _, _, err := e.admin()
		if err != nil {
			t.Fatal(err)
		}
		if round == 0 {
			for _, q := range []string{"CREATE DATABASE shop", "CREATE TABLE shop.orders (id INT PRIMARY KEY)"} {
				if _, err := db.ExecContext(ctx, q); err != nil {
					t.Fatal(err)
				}
			}
		}
		if _, err := db.ExecContext(ctx, "INSERT INTO shop.orders VALUES (?)", round); err != nil {
			t.Fatal(err)
		}
		n := 0
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM shop.orders").Scan(&n); err != nil || n != round+1 {
			t.Fatalf("start %d: %d orders, %v", round, n, err)
		}
		_ = db.Close()
		began = time.Now()
		e.Sup.Stop(procMySQL, 30*time.Second)
		t.Logf("MySQL stopped in %v", time.Since(began).Round(time.Millisecond))
	}
	all, _ := os.ReadFile(mysqlLog)
	if log := string(all); strings.Count(log, "Shutdown complete") != 3 || strings.Contains(log, "crash recovery") {
		t.Errorf("MySQL didn't shut down cleanly every time:\n%s", log)
	}
}

func tailOf(file string) string {
	b, _ := os.ReadFile(file)
	return string(b[max(0, len(b)-4000):])
}

func size(dir string) (n int64) {
	_ = filepath.Walk(dir, func(_ string, i os.FileInfo, err error) error {
		if err == nil && !i.IsDir() {
			n += i.Size()
		}
		return nil
	})
	return n
}
