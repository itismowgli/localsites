package codesign

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

// The test binary is unsigned or ad hoc signed, so it can never match the certificate we require;
// it must not crash and must never claim a match.
func TestPeerOfSelf(t *testing.T) {
	dir, _ := os.MkdirTemp("/tmp", "lscs")
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		if c, err := ln.Accept(); err == nil {
			defer c.Close()
			buf := make([]byte, 1)
			c.Read(buf)
		}
	}()
	c, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	info, err := Peer(c)
	if err == nil && info.MatchesUs {
		t.Fatalf("an unsigned test binary matched: %+v", info)
	}
	if _, err := Peer(nopConn{}); err == nil {
		t.Fatal("a non-unix connection must be refused")
	}
}

func TestBundleOfNothing(t *testing.T) {
	if info, err := Bundle(t.TempDir()); err == nil && info.MatchesUs {
		t.Fatalf("an empty folder matched: %+v", info)
	}
}

type nopConn struct{ net.Conn }
