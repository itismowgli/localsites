package daemon

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/localsites/localsites/internal/codesign"
	"github.com/localsites/localsites/internal/handover"
	"github.com/localsites/localsites/internal/secrets"
	"github.com/localsites/localsites/internal/update"
)

// keyHandover is the update helper's side of giving the vault key to the new app (see package handover).
type keyHandover struct {
	ln      *net.UnixListener
	sock    string
	key     []byte
	cleanup func()
}

// prepareHandover reads the key (it never makes one) and opens the private socket; nil when there is
// nothing to hand over or any step fails (then the new app starts as before and finds no key to take).
func prepareHandover(p update.Plan) *keyHandover {
	if !p.Handover || p.StagedHash == "" || !secrets.VaultInUse() {
		return nil
	}
	key, err := secrets.ReadVaultKey("")
	if err != nil {
		if !errors.Is(err, secrets.ErrNotFound) {
			fmt.Fprintln(os.Stderr, "vault handover: the key can't be read:", err)
		}
		return nil
	}
	ln, sock, cleanup, err := handover.Listen()
	if err != nil {
		clear(key)
		fmt.Fprintln(os.Stderr, "vault handover: no socket:", err)
		return nil
	}
	return &keyHandover{ln: ln, sock: sock, key: key, cleanup: cleanup}
}

func (h *keyHandover) abandon() {
	if h != nil {
		clear(h.key)
		h.cleanup()
	}
}

// serve waits (up to two minutes) for the new app, then forgets the key and removes the socket.
func (h *keyHandover) serve(p update.Plan) {
	if h == nil {
		return
	}
	defer h.abandon()
	verify := func(c net.Conn) error {
		info, err := codesign.Peer(c)
		if err != nil {
			return err
		}
		return checkPeer(info, p.StagedHash, p.To)
	}
	if err := handover.Serve(h.ln, h.key, verify, 2*time.Minute); err != nil {
		fmt.Fprintln(os.Stderr, "vault handover: not done:", err)
		return
	}
	fmt.Fprintln(os.Stderr, "vault handover: done")
}

// checkPeer: the connecting program must be the staged build (its recorded code hash), signed like us,
// running from the installed app.
func checkPeer(info codesign.Info, stagedHash, app string) error {
	if !info.MatchesUs {
		return errors.New("the connecting program isn't signed like LocalSites")
	}
	if stagedHash == "" || info.CDHash != stagedHash {
		return errors.New("the connecting program isn't the new build")
	}
	got, err := filepath.EvalSymlinks(info.Path)
	if err != nil {
		return err
	}
	want, err := filepath.EvalSymlinks(app)
	if err != nil {
		return err
	}
	if got != want && got != filepath.Join(want, "Contents", "MacOS", "LocalSites") { // apps report their folder, plain programs their file
		return errors.New("the connecting program isn't the installed app")
	}
	return nil
}

// openApp starts the new app; with a handover its socket path (never the key) goes in the environment.
func openApp(p update.Plan, h *keyHandover) error {
	var args []string
	if h != nil {
		args = append(args, "--env", handover.EnvSocket+"="+h.sock)
	}
	if p.Then == "open-bg" {
		args = append(args, "-g")
	}
	args = append(args, p.To)
	if p.Then == "open-bg" {
		args = append(args, "--args", "--hidden")
	}
	return exec.Command("/usr/bin/open", args...).Run()
}
