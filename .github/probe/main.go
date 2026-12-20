//go:build windows

// A throwaway trial: how do the makers' Apache and MySQL start and stop under LocalSites' supervisor?
package main

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"

	"github.com/localsites/localsites/internal/proc"
)

func event(format string, pid int) error {
	n, _ := windows.UTF16PtrFromString(fmt.Sprintf(format, pid))
	h, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, n)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	return windows.SetEvent(h)
}

func tail(f string, n int) {
	b, _ := os.ReadFile(f)
	l := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(l) > n {
		l = l[len(l)-n:]
	}
	for _, x := range l {
		fmt.Println("    |", strings.TrimRight(x, "\r"))
	}
}

func up(addr string, d time.Duration) bool {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if c, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
			c.Close()
			return true
		}
	}
	return false
}

// try starts spec, then stops it with Ctrl+Break (ev empty) or with the program's own event.
func try(what string, spec proc.Spec, addr, ev, log string) {
	fmt.Printf("\n== %s\n", what)
	_ = os.Remove(log)
	s := proc.New()
	t := time.Now()
	if err := s.Start(spec); err != nil {
		fmt.Println("  start failed:", err)
		return
	}
	ok := up(addr, 60*time.Second)
	pid := s.Status(spec.Name).PID
	fmt.Printf("  answers: %v after %v, pid %d\n", ok, time.Since(t).Round(time.Millisecond), pid)
	if addr == "127.0.0.1:18080" && ok {
		if r, err := http.Get("http://" + addr + "/"); err == nil {
			fmt.Println("  page:", r.Status, r.Header.Get("Server"))
			r.Body.Close()
		}
	}
	time.Sleep(2 * time.Second)
	t = time.Now()
	if ev != "" {
		fmt.Println("  event:", event(ev, pid))
		for time.Since(t) < 20*time.Second && s.Status(spec.Name).Running && s.Status(spec.Name).PID == pid {
			time.Sleep(50 * time.Millisecond)
		}
		fmt.Printf("  ended by itself: %v after %v\n", !s.Status(spec.Name).Running, time.Since(t).Round(time.Millisecond))
		s.Stop(spec.Name, time.Second)
	} else {
		s.Stop(spec.Name, 20*time.Second)
		fmt.Printf("  stop took %v (20 s means forced)\n", time.Since(t).Round(time.Millisecond))
	}
	time.Sleep(500 * time.Millisecond)
	fmt.Println("  port still open:", up(addr, 300*time.Millisecond))
	tail(log, 12)
}

func main() {
	root := os.Args[1]
	sl := filepath.ToSlash
	work := filepath.Join(root, "work with space")
	_ = os.MkdirAll(filepath.Join(work, "www"), 0o700)
	_ = os.WriteFile(filepath.Join(work, "www", "index.html"), []byte("hello"), 0o600)
	ap := filepath.Join(root, "apache", "Apache24")
	elog := filepath.Join(work, "apache-error.log")
	conf := filepath.Join(work, "httpd.conf")
	mods := ""
	for _, m := range []string{"authz_core", "dir", "mime"} {
		mods += fmt.Sprintf("LoadModule %s_module \"%s/modules/mod_%s.so\"\n", m, sl(ap), m)
	}
	_ = os.WriteFile(conf, []byte(fmt.Sprintf("ServerRoot %q\nListen 127.0.0.1:18080\nPidFile %q\nServerName localhost\n%sTypesConfig %q\nErrorLog %q\nDocumentRoot %q\n<Directory %q>\nRequire all granted\n</Directory>\n",
		sl(work), sl(work)+"/httpd.pid", mods, sl(ap)+"/conf/mime.types", sl(elog), sl(work)+"/www", sl(work)+"/www")), 0o600)
	a := proc.Spec{Name: "apache", Cmd: filepath.Join(ap, "bin", "httpd.exe"), Args: []string{"-f", sl(conf)}, Log: filepath.Join(work, "apache-out.log")}
	try("Apache, Ctrl+Break", a, "127.0.0.1:18080", "", elog)
	try("Apache, its own event", a, "127.0.0.1:18080", "ap%d_shutdown", elog)
	tail(a.Log, 10)

	dirs, _ := filepath.Glob(filepath.Join(root, "mysql", "mysql-*"))
	my, data, mlog := dirs[0], filepath.Join(work, "mysql"), filepath.Join(work, "mysql.log")
	cnf := filepath.Join(work, "my.cnf")
	_ = os.WriteFile(cnf, []byte(fmt.Sprintf("[mysqld]\nbasedir=%q\ndatadir=%q\nport=13306\nbind-address=127.0.0.1\nmysqlx=OFF\nlog-error=%q\nskip-name-resolve\ninnodb_buffer_pool_size=64M\n", sl(my), sl(data), sl(mlog))), 0o600)
	d := filepath.Join(my, "bin", "mysqld.exe")
	t := time.Now()
	out, err := exec.Command(d, "--defaults-file="+cnf, "--initialize-insecure").CombinedOutput()
	fmt.Printf("\nMySQL first-time setup: %v after %v %s\n", err, time.Since(t).Round(time.Millisecond), out)
	tail(mlog, 10)
	for _, extra := range [][]string{nil, {"--no-monitor"}} {
		m := proc.Spec{Name: "mysql", Cmd: d, Args: append([]string{"--defaults-file=" + cnf}, extra...), Log: filepath.Join(work, "mysql-out.log")}
		try(fmt.Sprint("MySQL ", extra, ", Ctrl+Break"), m, "127.0.0.1:13306", "", mlog)
		try(fmt.Sprint("MySQL ", extra, ", its own event"), m, "127.0.0.1:13306", "MySQLShutdown%d", mlog)
		tail(m.Log, 5)
	}
}
