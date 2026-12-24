package agentcfg

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// handshakeTimeout is how long the MCP server may take to answer "initialize", as an agent app would wait.
var handshakeTimeout = 10 * time.Second

// check says whether an agent app's "localsites" entry works: it starts this LocalSites (the same file, so a
// settings file can never make LocalSites run another program) as an MCP server, isn't switched off, and the
// server answers the MCP handshake the way an agent app would see it.
func check(e map[string]any, exe string) (bool, string) {
	cmd, _ := e["command"].(string)
	t, _ := e["type"].(string)
	args, okArgs := stringList(e["args"])
	switch {
	case e["disabled"] == true:
		return false, "LocalSites is switched off in this app's settings"
	case t != "" && t != "stdio":
		return false, fmt.Sprintf("The LocalSites entry uses %q; LocalSites runs as a local program (stdio). Connect again to fix it", t)
	case !sameFile(cmd, exe):
		return false, "The LocalSites entry starts another copy of LocalSites or another program. Connect again to fix it"
	case !okArgs || len(args) == 0 || args[0] != "mcp" || len(args) > 2 || len(args) == 2 && args[1] != "--allow-secrets":
		return false, "The LocalSites entry doesn't start LocalSites as an MCP server (\"mcp\" is missing). Connect again to fix it"
	}
	if err := handshake(exe, args); err != nil {
		return false, "LocalSites' MCP server didn't answer: " + err.Error()
	}
	return true, ""
}

func stringList(v any) ([]string, bool) {
	if v == nil {
		return nil, true
	}
	l, ok := v.([]any)
	out := make([]string, 0, len(l))
	for _, x := range l {
		s, isStr := x.(string)
		if !isStr {
			return nil, false
		}
		out = append(out, s)
	}
	return out, ok
}

func sameFile(a, b string) bool {
	sa, err1 := os.Stat(a)
	sb, err2 := os.Stat(b)
	return a != "" && err1 == nil && err2 == nil && os.SameFile(sa, sb)
}

// handshake starts the server and sends MCP's "initialize", as agent apps do, then closes it.
func handshake(exe string, args []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), handshakeTimeout)
	defer cancel()
	c := exec.CommandContext(ctx, exe, args...)
	in, err := c.StdinPipe()
	if err != nil {
		return err
	}
	out, err := c.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr strings.Builder
	c.Stderr = &stderr
	if err := c.Start(); err != nil {
		return err
	}
	defer func() { in.Close(); _ = c.Wait() }() // closing stdin ends the server
	fmt.Fprintln(in, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"localsites-check","title":"LocalSites settings check"}}}`)
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	if !sc.Scan() {
		in.Close()
		_ = c.Wait() // stderr is complete only after this
		if ctx.Err() != nil {
			return errors.New("no answer in time")
		}
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return errors.New(strings.SplitN(msg, "\n", 2)[0])
		}
		return errors.New("it stopped without answering")
	}
	var r struct {
		Result struct {
			ServerInfo struct{ Name string } `json:"serverInfo"`
		} `json:"result"`
		Error *struct{ Message string } `json:"error"`
	}
	switch {
	case json.Unmarshal(sc.Bytes(), &r) != nil:
		return errors.New("it didn't answer in MCP's format")
	case r.Error != nil:
		return errors.New(r.Error.Message)
	case r.Result.ServerInfo.Name != "localsites":
		return fmt.Errorf("another MCP server answered (%q)", r.Result.ServerInfo.Name)
	}
	return nil
}
