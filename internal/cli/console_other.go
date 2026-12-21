//go:build !windows

package cli

import (
	"errors"
	"time"
)

// askHere: the Mac and Linux apps ask in their own window.
const askHere = false

func stdinIsConsole() bool { return false }

func readConsoleLine(time.Duration) (string, error) { return "", errors.New("not on this system") }
