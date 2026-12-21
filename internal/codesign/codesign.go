// Package codesign tells which program is on the other end of a unix socket, or inside an app folder,
// from its macOS code signature (the kernel's identity for the process, never a process id).
package codesign

// Info describes one signed program.
type Info struct {
	CDHash     string // hex code directory hash: names exactly one build
	Path       string // the program's path (an .app folder for apps)
	Identifier string
	MatchesUs  bool // signed with the same certificate and identifier as the running program
}
