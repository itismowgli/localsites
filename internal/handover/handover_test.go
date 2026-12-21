//go:build unix

package handover

import (
	"bytes"
	"errors"
	"net"
	"os"
	"testing"
	"time"
)

func run(t *testing.T, serverVerify, clientVerify Verify, keep func([]byte) error) (serr, cerr error) {
	t.Helper()
	ln, sock, cleanup, err := Listen()
	if err != nil {
		t.Fatal(err)
	}
	dir := sock[:len(sock)-2]
	if fi, _ := os.Stat(dir); fi.Mode().Perm() != 0o700 {
		t.Fatalf("folder is %v", fi.Mode().Perm())
	}
	if fi, _ := os.Stat(sock); fi.Mode().Perm() != 0o600 {
		t.Fatalf("socket is %v", fi.Mode().Perm())
	}
	key := bytes.Repeat([]byte{7}, 32)
	done := make(chan error, 1)
	go func() { done <- Serve(ln, key, serverVerify, 5*time.Second) }()
	cerr = Receive(sock, clientVerify, keep)
	serr = <-done
	cleanup()
	if _, err := os.Stat(dir); err == nil {
		t.Fatal("socket folder not removed")
	}
	return
}

func yes(net.Conn) error { return nil }

func TestHandoverSendsKeyAndWaitsForOk(t *testing.T) {
	var got []byte
	serr, cerr := run(t, yes, yes, func(k []byte) error { got = bytes.Clone(k); return nil })
	if serr != nil || cerr != nil || !bytes.Equal(got, bytes.Repeat([]byte{7}, 32)) {
		t.Fatalf("serve=%v receive=%v key=%x", serr, cerr, got)
	}
}

func TestHandoverRefusedPeerGetsNoKey(t *testing.T) {
	kept := false
	serr, _ := run(t, func(net.Conn) error { return errors.New("wrong build") }, yes, func([]byte) error { kept = true; return nil })
	if serr == nil || kept {
		t.Fatalf("a refused peer got the key: %v kept=%v", serr, kept)
	}
}

func TestHandoverNoOkWhenKeepFails(t *testing.T) {
	serr, cerr := run(t, yes, yes, func([]byte) error { return errors.New("can't save") })
	if serr == nil || cerr == nil {
		t.Fatalf("serve=%v receive=%v: the helper must not take silence for success", serr, cerr)
	}
}

func TestHandoverClientRefusesWrongHelper(t *testing.T) {
	kept := false
	_, cerr := run(t, yes, func(net.Conn) error { return errors.New("not LocalSites") }, func([]byte) error { kept = true; return nil })
	if cerr == nil || kept {
		t.Fatal("the app took a key from an unverified helper")
	}
}

func TestServeTimesOut(t *testing.T) {
	ln, _, cleanup, _ := Listen()
	defer cleanup()
	if err := Serve(ln, make([]byte, 32), yes, 50*time.Millisecond); err == nil {
		t.Fatal("no connection must be an error")
	}
}
