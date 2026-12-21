//go:build darwin

package api

import (
	"net"
	"path/filepath"
	"testing"
)

// identify on a real socket: it finds the go test binary's parent chain without crashing.
func TestIdentifyRealSocket(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Skip(err)
	}
	defer ln.Close()
	go func() {
		c, _ := net.Dial("unix", sock)
		if c != nil {
			defer c.Close()
			select {}
		}
	}()
	c, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	who := identify(c)
	if who.ID == "" {
		t.Fatal("no identity")
	}
	t.Logf("caller: %+v", who)
}
