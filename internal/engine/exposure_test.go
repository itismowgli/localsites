package engine

import (
	"errors"
	"strings"
	"testing"

	"github.com/localsites/localsites/internal/paths"
)

// Lines as the Linux kernel writes them in /proc/net/tcp and /proc/net/tcp6 (state 0A = listening).
const procTCP = `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 1 1 0
   1: 00000000:1F91 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 2 1 0
   2: 0501A8C0:1F92 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 3 1 0
   3: 0100007F:1F96 00000000:0000 01 00000000:00000000 00:00000000 00000000  1000        0 4 1 0
   4: 00000000:ZZZZ 00000000:0000 0A
   5: garbage
   6: 0200007F:1F97 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 5 1 0
`

const procTCP6 = `  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 00000000000000000000000001000000:1F93 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 1 1 0
   1: 00000000000000000000000000000000:1F94 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 2 1 0
   2: 0000000000000000FFFF00000100007F:1F95 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 3 1 0
`

func TestParseProcNetTCP(t *testing.T) {
	got, err := parseProcNetTCP(strings.NewReader(procTCP + procTCP6))
	if err != nil {
		t.Fatal(err)
	}
	want := map[int]bool{8081: true, 8082: true, 8084: true}
	if len(got) != len(want) {
		t.Fatalf("exposed ports = %v, want %v", got, want)
	}
	for p := range want {
		if !got[p] {
			t.Errorf("port %d should be reachable from the network: %v", p, got)
		}
	}
}

func TestExposureCheckWarnsWhenItCannotLook(t *testing.T) {
	old := exposedPorts
	defer func() { exposedPorts = old }()
	exposedPorts = func() (map[int]bool, error) { return nil, errors.New("no permission") }
	e := &Engine{P: paths.Paths{Home: t.TempDir()}}
	out := e.exposureChecks([]SiteView{{Name: "demo", Enabled: true, Runtime: "app", Port: 3000}})
	if len(out) != 1 || out[0].Status != "warn" || !strings.Contains(out[0].Detail, "no permission") ||
		!strings.Contains(out[0].Name, "reachable from the network") {
		t.Fatalf("want one warning with the reason, got %+v", out)
	}
}
