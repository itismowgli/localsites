//go:build !(darwin && cgo)

package codesign

import (
	"errors"
	"net"
)

var errNo = errors.New("code signatures are checked on macOS only")

func Peer(net.Conn) (Info, error) { return Info{}, errNo }
func Bundle(string) (Info, error) { return Info{}, errNo }
