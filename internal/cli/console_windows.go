//go:build windows

package cli

import (
	"bufio"
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

// askHere: on Windows the connection question is asked in the terminal.
const askHere = true

// stdinIsConsole: input comes from the keyboard's console, not a pipe or file.
func stdinIsConsole() bool {
	var mode uint32
	return windows.GetConsoleMode(windows.Handle(os.Stdin.Fd()), &mode) == nil
}

// readConsoleLine reads one line from the console itself (CONIN$), never from stdin, so a program can't answer for the person.
func readConsoleLine(timeout time.Duration) (string, error) {
	f, err := os.OpenFile("CONIN$", os.O_RDWR, 0)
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
