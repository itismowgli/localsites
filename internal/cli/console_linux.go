//go:build linux

package cli

import (
	"bufio"
	"errors"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// askHere: on Linux the connection question is asked in the terminal when the app isn't open.
const askHere = true

// stdinIsConsole: input comes from a terminal, not a pipe or file.
func stdinIsConsole() bool {
	_, err := unix.IoctlGetTermios(int(os.Stdin.Fd()), unix.TCGETS)
	return err == nil
}

// readConsoleLine reads one line from the controlling terminal (/dev/tty), never from stdin, so a program can't answer for the person.
func readConsoleLine(timeout time.Duration) (string, error) {
	f, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	type result struct {
		line string
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		line, err := bufio.NewReader(f).ReadString('\n')
		ch <- result{line, err}
	}()
	select {
	case r := <-ch:
		return r.line, r.err
	case <-time.After(timeout):
		return "", errors.New("no answer")
	}
}
