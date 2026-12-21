package api

import (
	"errors"
	"testing"
)

type fakeProc struct {
	path string
	ppid int
}

func table(m map[int]fakeProc) procFn {
	return func(pid int) (string, int, error) {
		p, ok := m[pid]
		if !ok {
			return "", 0, errors.New("gone")
		}
		return p.path, p.ppid, nil
	}
}

func TestResolveProgram(t *testing.T) {
	self := func(p string) bool { return p == "/Apps/LocalSites.app/Contents/MacOS/LocalSites" }
	cases := []struct {
		name string
		tab  map[int]fakeProc
		pid  int
		want string
		ok   bool
	}{
		{"shells and LocalSites are skipped, the first app wins",
			map[int]fakeProc{50: {"/Apps/LocalSites.app/Contents/MacOS/LocalSites", 40}, 40: {"/bin/zsh", 30}, 30: {"/usr/bin/login", 20},
				20: {"/Apps/Term.app/Contents/MacOS/Term", 1}}, 50, "/Apps/Term.app/Contents/MacOS/Term", true},
		{"a script run by an app is its own program",
			map[int]fakeProc{50: {"/usr/bin/python3", 40}, 40: {"/Apps/Cursor.app/Contents/MacOS/Cursor", 1}}, 50, "/usr/bin/python3", true},
		{"nothing but shells above is an orphan",
			map[int]fakeProc{50: {"/Apps/LocalSites.app/Contents/MacOS/LocalSites", 40}, 40: {"/bin/bash", 1}}, 50, "", false},
		{"a missing process is an orphan", map[int]fakeProc{50: {"/bin/sh", 40}}, 50, "", false},
		{"a loop gives up", map[int]fakeProc{50: {"/bin/sh", 51}, 51: {"/bin/sh", 50}}, 50, "", false},
	}
	for _, c := range cases {
		got, ok := resolveProgram(c.pid, table(c.tab), self)
		if got != c.want || ok != c.ok {
			t.Errorf("%s: got %q %v", c.name, got, ok)
		}
	}
}

// If the first process gets another parent while we walk, its old parent may have exited: don't trust the answer.
func TestResolveProgramParentChanged(t *testing.T) {
	calls := 0
	info := func(pid int) (string, int, error) {
		switch pid {
		case 50:
			calls++
			if calls > 1 {
				return "/bin/sh", 1, nil // re-parented
			}
			return "/bin/sh", 40, nil
		}
		return "/Apps/X.app/Contents/MacOS/X", 1, nil
	}
	if _, ok := resolveProgram(50, info, func(string) bool { return false }); ok {
		t.Error("accepted a changed parent")
	}
}

func TestOutermostApp(t *testing.T) {
	for in, want := range map[string]string{
		"/Applications/Cursor.app/Contents/Frameworks/Cursor Helper.app/Contents/MacOS/Cursor Helper": "/Applications/Cursor.app",
		"/Applications/Cursor.app/Contents/MacOS/Cursor":                                              "/Applications/Cursor.app",
		"/usr/bin/python3":       "/usr/bin/python3",
		"/opt/my.apple/bin/tool": "/opt/my.apple/bin/tool",
	} {
		if got := outermostApp(in); got != want {
			t.Errorf("%s -> %s", in, got)
		}
	}
}

func TestLauncherName(t *testing.T) {
	for _, c := range []struct {
		path, goos string
		want       bool
	}{
		{`C:\Windows\System32\cmd.exe`, "windows", true},
		{"PWSH.EXE", "windows", true},
		{"powershell.exe", "windows", true},
		{"Code.exe", "windows", false},
		{"cmd.exe", "darwin", false},
		{"/bin/zsh", "darwin", true},
	} {
		if got := launcherName(c.path, c.goos); got != c.want {
			t.Errorf("launcherName(%q, %q) = %v, want %v", c.path, c.goos, got, c.want)
		}
	}
}
