package apps

import (
	"reflect"
	"testing"
)

func TestLineCommand(t *testing.T) {
	old := OS
	defer func() { OS = old }()
	OS = "linux"
	if n, a, ok := lineCommand(App{ID: "vscode", exec: []string{"/bin/code", "{}"}}, "/s/My Site/a.php", 12); !ok || n != "/bin/code" || !reflect.DeepEqual(a, []string{"-g", "/s/My Site/a.php:12"}) {
		t.Error(n, a, ok)
	}
	if _, _, ok := lineCommand(App{ID: "vscode", exec: []string{"flatpak", "run", "x", "{}"}}, "/a.php", 12); ok {
		t.Error("guessed the arguments of a .desktop entry")
	}
	OS = "darwin"
	if n, a, ok := lineCommand(App{ID: "phpstorm", Path: "/A/PhpStorm.app"}, "/a.php", 3); !ok || n != "/usr/bin/open" || !reflect.DeepEqual(a, []string{"-na", "/A/PhpStorm.app", "--args", "--line", "3", "/a.php"}) {
		t.Error(n, a, ok)
	}
	if _, _, ok := lineCommand(App{ID: "nova", Path: "/A/Nova.app"}, "/a.php", 3); ok {
		t.Error("nova has no known way")
	}
}
