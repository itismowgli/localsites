//go:build !windows

package secrets

// newWinStore only exists so New compiles everywhere; Windows is the one place it runs.
func newWinStore(file *fileStore) Store { return file }
