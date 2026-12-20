//go:build !windows

package programs

// CheckVC is only about Windows.
func CheckVC() error { return nil }
