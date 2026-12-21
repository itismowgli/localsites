//go:build !unix

package secrets

// shortcut: no lock between processes on Windows; the vault isn't used there yet. Add LockFileEx with it.
func fileLock(string) func() (func(), error) {
	return func() (func(), error) { return func() {}, nil }
}
