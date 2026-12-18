//go:build !darwin

package daemon

func stopOldService(logFile string) error { return nil }
