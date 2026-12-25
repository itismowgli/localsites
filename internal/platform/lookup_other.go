//go:build !darwin

package platform

// LookupOutside is only needed on macOS.
func LookupOutside() {}
