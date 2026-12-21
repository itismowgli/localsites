// Package handover moves the vault key from the update helper (the old build) to the new app over a
// private unix socket, because the keychain only lets the build that made an item read it. The key
// never goes into a file, an argument, the environment or a log: only the socket's path does.
package handover

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"
)

// EnvSocket names the socket the new app connects to.
const EnvSocket = "LOCALSITES_HANDOVER"

// Verify decides whether the program on the other end of c is the right one.
type Verify func(c net.Conn) error

// Listen makes a private (0700) folder and a socket in it (0600). Call the returned cleanup when done.
func Listen() (ln *net.UnixListener, sock string, cleanup func(), err error) {
	dir, err := os.MkdirTemp("/tmp", "lsh") // short path: unix socket paths are limited to ~104 bytes
	if err != nil {
		return nil, "", nil, err
	}
	rm := func() { _ = os.RemoveAll(dir) }
	sock = filepath.Join(dir, "s")
	l, err := net.Listen("unix", sock)
	if err != nil {
		rm()
		return nil, "", nil, err
	}
	_ = os.Chmod(sock, 0o600)
	return l.(*net.UnixListener), sock, func() { l.Close(); rm() }, nil
}

// Serve accepts exactly one connection within wait, checks it with verify, sends key (length first) and
// waits for "ok". Nothing more is accepted afterwards. It does not clear key; the caller owns it.
func Serve(ln *net.UnixListener, key []byte, verify Verify, wait time.Duration) error {
	_ = ln.SetDeadline(time.Now().Add(wait))
	c, err := ln.Accept()
	if err != nil {
		return errors.New("the new app didn't connect in time")
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(30 * time.Second))
	if err := verify(c); err != nil {
		return err
	}
	msg := make([]byte, 4+len(key))
	defer clear(msg)
	binary.BigEndian.PutUint32(msg, uint32(len(key)))
	copy(msg[4:], key)
	if _, err := c.Write(msg); err != nil {
		return err
	}
	ack := make([]byte, 2)
	if _, err := io.ReadFull(c, ack); err != nil || string(ack) != "ok" {
		return errors.New("the new app didn't confirm it kept the key")
	}
	return nil
}

// Receive connects to sock, checks the helper with verify, reads the key and passes it to keep. Only when
// keep succeeds does it answer "ok" (so the helper, and then the caller, may forget the old copy).
// keep must not retain key: it is cleared on return.
func Receive(sock string, verify Verify, keep func(key []byte) error) error {
	c, err := net.DialTimeout("unix", sock, 10*time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(60 * time.Second))
	if err := verify(c); err != nil {
		return err
	}
	var n [4]byte
	if _, err := io.ReadFull(c, n[:]); err != nil {
		return err
	}
	size := binary.BigEndian.Uint32(n[:])
	if size != 32 {
		return errors.New("the key has the wrong length")
	}
	key := make([]byte, size)
	defer clear(key)
	if _, err := io.ReadFull(c, key); err != nil {
		return err
	}
	if err := keep(key); err != nil {
		return err
	}
	_, err = c.Write([]byte("ok"))
	return err
}
