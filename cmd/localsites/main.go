// Command localsites is the LocalSites CLI and background service (Linux packages and development;
// the Mac app carries the same tool inside its own binary). The commands are in internal/cli.
package main

import (
	"os"

	"github.com/localsites/localsites/internal/cli"
)

func main() { os.Exit(cli.Main(os.Args[1:])) }
