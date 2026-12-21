//go:build windows

package api

import "net"

// canProveApp: there is no signature to check and no Windows app yet (see callerTrust for the CLI).
func canProveApp() bool { return false }

// peerIsSelf: the program on the other end of c is LocalSites' own program file. A script can't send
// from that file, so "I'm the CLI" from anything else isn't trusted.
func peerIsSelf(c net.Conn) bool {
	pid, err := peerPID(c)
	if err != nil {
		return false
	}
	path, _, err := procInfo(pid)
	return err == nil && isSelfProgram(path)
}
