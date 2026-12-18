//go:build !(darwin && cgo)

package secrets

// Without cgo on macOS (or on other systems) there is no native store: the `security` tool is used.
func newNative() nativeBackend { return nil }
func selfTrusted() bool        { return false }
func fileLock(string) func() (func(), error) {
	return func() (func(), error) { return func() {}, nil }
}
