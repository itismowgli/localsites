//go:build !windows && !linux

package cli

import (
	"errors"
	"time"
)

// askHere: the Mac app asks in its own window.
const askHere = false

func stdinIsConsole() bool { return false }

func readConsoleLine(time.Duration) (string, error) { return "", errors.New("not on this system") }
