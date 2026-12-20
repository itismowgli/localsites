//go:build !windows

package paths

import "os"

func private(dir string) error { return os.MkdirAll(dir, 0o700) }
