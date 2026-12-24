//go:build !windows

package frontdoor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeValet writes the nginx file the way Valet does and notes every command it is given.
func fakeValet(t *testing.T) (v *Valet, ran func() string) {
	home := t.TempDir()
	nginx := filepath.Join(home, ".config", "valet", "Nginx")
	os.MkdirAll(nginx, 0o755)
	os.MkdirAll(filepath.Join(home, "parked", "theirs"), 0o755)
	os.WriteFile(filepath.Join(home, ".config", "valet", "config.json"), []byte(`{"paths":["`+filepath.Join(home, "parked")+`"]}`), 0o644)
	bin, log := filepath.Join(home, "valet"), filepath.Join(home, "log")
	os.WriteFile(bin, []byte(`#!/bin/sh
echo "$1 $2" >> '`+log+`'
if [ "$1" = proxy ]; then echo "proxy_pass $3;" > '`+nginx+`'/$2.test; else rm -f '`+nginx+`'/$2.test; fi
`), 0o755)
	return &Valet{Bin: bin, Home: home, StateFile: filepath.Join(home, "state.json"), TLD: "test"}, func() string {
		b, _ := os.ReadFile(log)
		os.Remove(log)
		return strings.TrimSpace(string(b))
	}
}

func TestValetKeepsTheAddressOfASwitchedOffProject(t *testing.T) {
	const apache, app = "https://127.0.0.1:8744", "http://127.0.0.1:3000"
	v, ran := fakeValet(t)
	step := func(what, want string, routes ...Route) {
		t.Helper()
		if _, err := v.Sync(routes); err != nil {
			t.Fatal(err)
		}
		if got := ran(); got != want {
			t.Errorf("%s: ran %q, want %q", what, got, want)
		}
	}
	on, off := Route{Domain: "shop.test", Backend: apache}, Route{Domain: "shop.test", Backend: apache, Off: true}
	step("never switched on: no address", "", off)
	step("first time on", "proxy shop", on)
	step("off", "", off)
	step("on again", "", on)
	step("another project switched on at the same address wins", "", on, off)
	step("hidden, renamed or deleted", "unproxy shop")

	appOn, appOff := Route{Domain: "next.test", Backend: app}, Route{Domain: "next.test", Backend: apache, Off: true}
	step("dev server on", "proxy next", appOn)
	step("dev server off: nothing would answer there", "unproxy next", appOff)

	theirs := Route{Domain: "theirs.test", Backend: apache}
	step("taken over from Valet", "proxy theirs", theirs)
	theirs.Off = true
	step("off: Valet serves it again", "unproxy theirs", theirs)
}
