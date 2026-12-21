//go:build !darwin && !linux && !windows

package api

import (
	"errors"
	"net"
)

// shortcut: Windows has no peer-program check yet, so the gate is off there (as before); LS-12 step 3.
const gateOS = false

var installedPrograms []string

func peerPID(net.Conn) (int, error)                   { return 0, errors.New("unsupported") }
func procInfo(int) (path string, ppid int, err error) { return "", 0, errors.New("unsupported") }
func programCaller(path string) Caller                { return Caller{ID: "path:" + path, Path: path} }
