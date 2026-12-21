//go:build !darwin && !linux && !windows

package api

import (
	"errors"
	"net"
)

const gateOS = false

const askInApp = true

const provenCLIOnly = false

const terminalAnswers = false

var installedPrograms []string

func peerPID(net.Conn) (int, error)                   { return 0, errors.New("unsupported") }
func procInfo(int) (path string, ppid int, err error) { return "", 0, errors.New("unsupported") }
func programCaller(path string) Caller                { return Caller{ID: "path:" + path, Path: path} }
