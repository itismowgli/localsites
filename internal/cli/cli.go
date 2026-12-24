// Package cli is the LocalSites CLI and background service.
//
//	localsites daemon                 run the background service (usually started automatically)
//	localsites status | sites         show what's running
//	localsites on|off <folder>        switch a project on/off
//	localsites set <folder> php=8.5 domain=shop.test docroot=public
//	localsites db list|create|backup|credentials <name>
//	localsites import sources|databases|database ...
//	localsites use 8.3 [folder]       set the PHP version of a project (default: the one you are in)
//	localsites which-php [dir]        the PHP binary for a folder (works without the service)
//	localsites shell-setup            make "php" and "composer" in your terminal follow the project
//	localsites new <name> --type laravel|wordpress|nextjs|php|static | --git <url> | --folder <path>   a new project
//	localsites worktree add|status|remove|prune|ls   a git worktree per branch, each at <branch>.<project address>
//	localsites connections [allow|remove]   programs allowed to use LocalSites
//	localsites call <method> '{"json":"params"}'   any API method (agents should use "localsites mcp")
//
// Add --json to any command for machine-readable output.
package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/localsites/localsites/internal/api"
	"github.com/localsites/localsites/internal/daemon"
	"github.com/localsites/localsites/internal/engine"
	"github.com/localsites/localsites/internal/importers"
	"github.com/localsites/localsites/internal/mcp"
	"github.com/localsites/localsites/internal/paths"
	"github.com/localsites/localsites/internal/services"
	"github.com/localsites/localsites/internal/terminal"
	"github.com/localsites/localsites/internal/version"
)

var jsonOut bool

// Main runs the command line tool with the arguments after the program name and returns the exit code.
func Main(osArgs []string) int {
	jsonOut = false
	var args []string
	for _, a := range osArgs {
		if a == "--json" {
			jsonOut = true
		} else {
			args = append(args, a)
		}
	}
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		usage()
		return 0
	}
	if len(args) > 1 && args[0] == "update-apply" { // the app-update helper (when the service runs from this tool)
		if err := daemon.ApplyUpdate(args[1]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return 0
	}
	if args[0] == "daemon" {
		if err := daemon.Run(); err != nil {
			fail(err)
		}
		return 0
	}
	self, _ := os.Executable()
	if c := terminal.BundledCLI(); c != "" {
		self = c // inside the Mac app: the "localsites" link, so the shims run it under that name
	}
	switch args[0] { // no service needed
	case "which-php":
		if err := whichPHP(args[1:]); err != nil {
			fail(err)
		}
		return 0
	case "shell-setup":
		if err := shellSetup(self); err != nil {
			fail(err)
		}
		return 0
	}
	if args[0] == "mcp" && len(args) > 1 && args[1] == "config" {
		printMCPConfig(self)
		return 0
	}
	c, err := daemon.Ensure(self)
	if err != nil {
		fail(err)
	}
	if err := run(c.As(cliClient()), args); err != nil {
		fail(err)
	}
	return 0
}

// Known reports whether name is a command of this tool (the Mac app runs it when given one as its first
// argument). Not the app's own arguments: daemon, mcp, notify and update-*.
func Known(name string) bool {
	switch name {
	case "status", "sites", "ls", "on", "off", "set", "use", "quit", "apply", "restart", "stop", "logs", "db",
		"import", "open", "notices", "hide", "unhide", "hidden", "rename", "trash", "new", "worktree", "worktrees",
		"apps", "methods", "version", "settings", "folders", "install", "connect-db", "restore-env", "doctor",
		"setup", "check", "connections", "debug-bundle", "call", "which-php", "shell-setup", "help", "--json":
		return true
	}
	return false
}

// cliClient names the caller: "cli" when a person types in a terminal, "cli-script" otherwise
// (scripts and agents with a shell), whose risky calls wait for approval in the app like an agent's.
func cliClient() string {
	for _, f := range []*os.File{os.Stdin, os.Stdout} {
		if st, err := f.Stat(); err != nil || st.Mode()&os.ModeCharDevice == 0 {
			return "cli-script"
		}
	}
	return "cli"
}

func run(c *api.Client, a []string) error {
	need := func(n int, help string) error {
		if len(a) < n {
			return fmt.Errorf("usage: localsites %s", help)
		}
		return nil
	}
	switch a[0] {
	case "status":
		return show(c, "status", nil, printStatus)
	case "sites", "ls":
		return show(c, "sites.list", nil, printSites)
	case "on", "off":
		if err := need(2, a[0]+" <folder>"); err != nil {
			return err
		}
		on := a[0] == "on"
		return show(c, "sites.update", map[string]any{"folder": a[1], "enabled": on}, printLog)
	case "set":
		if err := need(3, "set <folder> key=value ... (php, domain, docroot, db_server, database, enabled)"); err != nil {
			return err
		}
		p := map[string]any{"folder": a[1]}
		for _, kv := range a[2:] {
			k, v, ok := strings.Cut(kv, "=")
			if !ok {
				return fmt.Errorf("expected key=value, got %q", kv)
			}
			if k == "enabled" {
				p[k] = v == "1" || v == "on" || v == "true" || v == "yes"
			} else {
				p[k] = v
			}
		}
		return show(c, "sites.update", p, printLog)
	case "use":
		if err := need(2, "use <php version> [folder]"); err != nil {
			return err
		}
		folder := ""
		if len(a) > 2 {
			folder = a[2]
		} else {
			b, err := c.Call("sites.list", nil)
			if err != nil {
				return err
			}
			var sites []engine.SiteView
			if err := json.Unmarshal(b, &sites); err != nil {
				return err
			}
			cwd, _ := os.Getwd()
			if folder = projectAt(sites, cwd); folder == "" {
				return fmt.Errorf("%s is not inside a LocalSites project. Give the project: localsites use %s <folder>", cwd, a[1])
			}
		}
		return show(c, "sites.update", map[string]any{"folder": folder, "php": a[1]}, printLog)
	case "quit":
		if _, err := c.Call("quit", nil); err != nil {
			return err
		}
		// Wait until the service and everything it runs have stopped
		for i := 0; i < 240; i++ {
			if _, err := api.Dial(paths.Default()); err != nil {
				fmt.Println("LocalSites stopped")
				return nil
			}
			time.Sleep(250 * time.Millisecond)
		}
		return fmt.Errorf("LocalSites is still stopping; check %s", paths.Default().Logs)
	case "apply", "restart", "stop":
		return show(c, a[0], nil, printLog)
	case "logs":
		if err := need(2, "logs apache|mysql|site-error|site-access|site-php [folder]"); err != nil {
			return err
		}
		p := map[string]any{"kind": a[1]}
		if len(a) > 2 {
			p["folder"] = a[2]
		}
		return show(c, "logs", p, func(b []byte) error {
			var r struct{ Text string }
			_ = json.Unmarshal(b, &r)
			fmt.Println(r.Text)
			return nil
		})
	case "db":
		if err := need(2, "db list|create|backup|credentials|renew-login <name>"); err != nil {
			return err
		}
		switch a[1] {
		case "list", "ls":
			return show(c, "db.list", nil, printDBs)
		case "create", "backup", "credentials":
			if err := need(3, "db "+a[1]+" <name>"); err != nil {
				return err
			}
			return show(c, "db."+a[1], map[string]any{"name": a[2]}, printJSON)
		case "renew-login":
			// localsites db renew-login <name> [--project <folder>]
			if err := need(3, "db renew-login <name> [--project <folder>]"); err != nil {
				return err
			}
			p := map[string]any{"name": a[2]}
			if len(a) == 5 && a[3] == "--project" {
				p["folder"] = a[4]
			} else if len(a) != 3 {
				return errors.New("usage: db renew-login <name> [--project <folder>]")
			}
			return show(c, "db.renew_login", p, printJSON)
		}
	case "import":
		return importCmd(c, a[1:])
	case "open":
		// localsites open <folder> [editor|terminal|browser|<app id>] [--remember]
		if err := need(2, "open <folder> [editor|terminal|browser|<app id>] [--remember]"); err != nil {
			return err
		}
		p := map[string]any{"folder": a[1]}
		for _, x := range a[2:] {
			if x == "--remember" {
				p["remember"] = true
			} else {
				p["app"] = x
			}
		}
		_, err := c.Call("open", p)
		return err
	case "notices":
		// localsites notices [read | clear | quiet <minutes|off|on>]
		if len(a) > 1 {
			switch a[1] {
			case "read":
				return show(c, "notices.read", nil, printLog)
			case "clear":
				return show(c, "notices.clear", nil, printLog)
			case "quiet":
				if err := need(3, "notices quiet <minutes|on|off>"); err != nil {
					return err
				}
				m := map[string]int{"off": 0, "on": -1}
				mins, ok := m[a[2]]
				if !ok {
					n, err := strconv.Atoi(a[2])
					if err != nil {
						return errors.New("give minutes, on (until turned off) or off")
					}
					mins = n
				}
				_, err := c.Call("notices.quiet", map[string]any{"minutes": mins})
				return err
			}
			return errors.New("usage: localsites notices [read | clear | quiet <minutes|on|off>]")
		}
		return show(c, "notices.list", nil, printNotices)
	case "hide", "unhide":
		if err := need(2, a[0]+" <folder>"); err != nil {
			return err
		}
		return show(c, "sites."+a[0], map[string]any{"folder": a[1]}, printLog)
	case "hidden":
		return show(c, "sites.hidden", nil, printJSON)
	case "rename":
		if err := need(3, "rename <folder> <new name>"); err != nil {
			return err
		}
		return show(c, "sites.rename", map[string]any{"folder": a[1], "new_name": strings.Join(a[2:], " ")}, printLog)
	case "trash":
		// localsites trash <folder> --confirm <name>
		if len(a) != 4 || a[2] != "--confirm" {
			return errors.New("usage: localsites trash <folder> --confirm <folder name>   (moves the folder to the Trash; the database is kept)")
		}
		return show(c, "sites.trash", map[string]any{"folder": a[1], "name": a[3]}, printLog)
	case "new":
		return newProject(c, a[1:])
	case "worktree", "worktrees":
		// localsites worktree add <folder> <branch> [--from <base>] [--copy-db] [--no-env] [--no-install] | add <folder> --pr <number> [--run] | status | remove | prune | ls
		const use = "usage: localsites worktree add <folder> <branch> [--from <base>] [--copy-db] [--no-env] [--no-install]\n" +
			"       localsites worktree add <folder> --pr <number> [--run] [--copy-db]   (--run: switch it on, with .env and packages)\n" +
			"       localsites worktree status <folder> | prune <folder> | ls [folder]\n" +
			"       localsites worktree remove <folder> [--force] [--delete-branch] [--delete-db]"
		if len(a) < 2 {
			return errors.New(use)
		}
		switch {
		case a[1] == "add" && len(a) >= 4:
			p := map[string]any{"folder": a[2]}
			flags := 4
			if a[3] == "--pr" {
				flags = 3
			} else {
				p["branch"] = a[3]
			}
			for i := flags; i < len(a); i++ {
				switch a[i] {
				case "--pr":
					if i++; i >= len(a) || flags != 3 {
						return errors.New(use)
					}
					n, err := strconv.Atoi(strings.TrimPrefix(a[i], "#"))
					if err != nil || n < 1 {
						return errors.New("that isn't a pull request number: " + a[i])
					}
					p["pr"] = n
				case "--run":
					if flags != 3 {
						return errors.New(use)
					}
					p["enabled"], p["copy_env"], p["install"] = true, true, true
				case "--from":
					if i++; i >= len(a) {
						return errors.New(use)
					}
					p["base"] = a[i]
				case "--copy-db":
					p["database"] = "copy"
				case "--no-env":
					p["copy_env"] = false
				case "--no-install":
					p["install"] = false
				default:
					return errors.New(use)
				}
			}
			return show(c, "worktree.add", p, printLog)
		case a[1] == "status" && len(a) == 3:
			return show(c, "worktree.status", map[string]any{"folder": a[2]}, printWorktreeStatus)
		case a[1] == "prune" && len(a) == 3:
			return show(c, "worktree.prune", map[string]any{"folder": a[2]}, printLog)
		case a[1] == "remove" && len(a) >= 3:
			p := map[string]any{"folder": a[2]}
			for _, f := range a[3:] {
				switch f {
				case "--force":
					p["force"] = true
				case "--delete-branch":
					p["delete_branch"] = true
				case "--delete-db":
					p["delete_database"] = true
				default:
					return errors.New(use)
				}
			}
			return show(c, "worktree.remove", p, printLog)
		case a[1] == "ls" && len(a) <= 3:
			if len(a) == 3 {
				return show(c, "worktree.list", map[string]any{"folder": a[2]}, printWorktrees)
			}
			b, err := c.Call("sites.list", nil)
			if err != nil {
				return err
			}
			var all, wts []map[string]any
			_ = json.Unmarshal(b, &all)
			for _, s := range all {
				if s["worktree_of"] != nil {
					wts = append(wts, map[string]any{"folder": s["folder"], "branch": s["branch"], "domain": s["domain"], "path": s["path"]})
				}
			}
			b, _ = json.Marshal(wts)
			if jsonOut {
				return printJSON(b)
			}
			return printWorktrees(b)
		}
		return errors.New(use)
	case "apps":
		// localsites apps                         installed apps and the chosen defaults
		// localsites apps default editor <id>     choose (ask = every time, none = forget)
		if len(a) >= 4 && a[1] == "default" {
			id := a[3]
			if id == "none" {
				id = ""
			}
			return show(c, "apps.default", map[string]any{"kind": a[2], "app": id}, printLog)
		}
		return show(c, "apps.list", nil, printApps)
	case "methods":
		return show(c, "methods", nil, printJSON)
	case "version":
		return show(c, "version", nil, func(b []byte) error {
			var v struct {
				Version   string
				Changelog []struct{ Version, Date, Title string }
			}
			_ = json.Unmarshal(b, &v)
			fmt.Println("LocalSites", v.Version)
			for _, c := range v.Changelog {
				fmt.Printf("  %s  %s  %s\n", c.Version, c.Date, c.Title)
			}
			return nil
		})
	case "settings":
		if len(a) == 1 {
			return show(c, "settings.get", nil, printJSON)
		}
		// localsites settings key=value ...   (php.<key>=value for php.ini, empty value resets)
		p := map[string]any{}
		ini := map[string]any{}
		for _, kv := range a[1:] {
			k, v, ok := strings.Cut(kv, "=")
			if !ok {
				return fmt.Errorf("expected key=value, got %q", kv)
			}
			switch {
			case strings.HasPrefix(k, "php."):
				ini[strings.TrimPrefix(k, "php.")] = v
			case strings.HasSuffix(k, "_port"):
				var n int
				if _, err := fmt.Sscan(v, &n); err != nil {
					return fmt.Errorf("%s must be a number", k)
				}
				p[k] = n
			case k == "start_at_login":
				p[k] = v == "on" || v == "true" || v == "1" || v == "yes"
			default:
				p[k] = v
			}
		}
		if len(ini) > 0 {
			p["php_ini"] = ini
		}
		return show(c, "settings.update", p, printLog)
	case "folders":
		// localsites folders | folders add <path> [label] [auto|flat|groups] | folders remove <label>
		b, err := c.Call("settings.get", nil)
		if err != nil {
			return err
		}
		var st struct {
			Roots []map[string]string `json:"roots"`
		}
		_ = json.Unmarshal(b, &st)
		if len(a) == 1 {
			w := table("LABEL", "LAYOUT", "PATH")
			for _, r := range st.Roots {
				l := r["layout"]
				if l == "" {
					l = "auto"
				}
				fmt.Fprintf(w, "%s\t%s\t%s\n", r["label"], l, r["path"])
			}
			return w.Flush()
		}
		switch a[1] {
		case "add":
			if err := need(3, "folders add <path> [label] [auto|flat|groups]"); err != nil {
				return err
			}
			r := map[string]string{"path": a[2]}
			if len(a) > 3 {
				r["label"] = a[3]
			}
			if len(a) > 4 {
				r["layout"] = a[4]
			}
			st.Roots = append(st.Roots, r)
		case "remove":
			if err := need(3, "folders remove <label>"); err != nil {
				return err
			}
			keep := []map[string]string{} // not nil: null would mean "no change"
			for _, r := range st.Roots {
				if r["label"] != a[2] {
					keep = append(keep, r)
				}
			}
			st.Roots = keep
		default:
			return fmt.Errorf("usage: localsites folders [add <path> [label] [layout] | remove <label>]")
		}
		return show(c, "settings.update", map[string]any{"roots": st.Roots}, printLog)
	case "install":
		if err := need(2, "install <project>"); err != nil {
			return err
		}
		return show(c, "sites.install", map[string]any{"folder": a[1]}, printJSON)
	case "connect-db":
		if err := need(3, "connect-db <folder> <database>"); err != nil {
			return err
		}
		return show(c, "sites.connect_db", map[string]any{"folder": a[1], "name": a[2]}, printLog)
	case "restore-env":
		if err := need(2, "restore-env <folder>"); err != nil {
			return err
		}
		return show(c, "sites.restore_env", map[string]any{"folder": a[1]}, printLog)
	case "mcp":
		allow := len(a) > 1 && a[1] == "--allow-secrets"
		srv := &mcp.Server{API: c.As("mcp"), AllowSecrets: allow, Version: version.Version}
		return srv.Serve(os.Stdin, os.Stdout)
	case "doctor":
		return show(c, "doctor", nil, printChecks)
	case "connections":
		return connections(c, a[1:])
	case "setup":
		if len(a) > 1 && a[1] == "fix" {
			return show(c, "setup.run", map[string]any{"ids": a[2:]}, printSetup)
		}
		return show(c, "setup.status", nil, printSetup)
	case "check":
		if err := need(2, "check <folder>"); err != nil {
			return err
		}
		return show(c, "sites.check", map[string]any{"folder": a[1]}, printChecks)
	case "debug-bundle":
		return show(c, "debug.bundle", nil, func(b []byte) error {
			var r struct{ File string }
			_ = json.Unmarshal(b, &r)
			fmt.Println("Debug bundle (secrets removed):", r.File)
			return nil
		})
	case "call":
		if err := need(2, "call <method> [json]"); err != nil {
			return err
		}
		var params any
		if len(a) > 2 {
			if err := json.Unmarshal([]byte(a[2]), &params); err != nil {
				return fmt.Errorf("params must be JSON: %w", err)
			}
		}
		jsonOut = true
		return show(c, a[1], params, nil)
	}
	return fmt.Errorf("unknown command %q (try: localsites help)", a[0])
}

func importCmd(c *api.Client, a []string) error {
	if len(a) == 0 || a[0] == "sources" {
		return show(c, "import.sources", nil, func(b []byte) error {
			var src []importers.Source
			_ = json.Unmarshal(b, &src)
			w := table("SOURCE", "NAME", "INSTALLED", "MYSQL")
			for _, s := range src {
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", s.ID, s.Name, yes(s.Found), yes(s.MySQLUp))
			}
			return w.Flush()
		})
	}
	// import databases <source> [--user root]          (password read from stdin or LOCALSITES_SOURCE_PASSWORD)
	// import database <source> <name> [--user root]
	user := "root"
	var rest []string
	for i := 1; i < len(a); i++ {
		if a[i] == "--user" && i+1 < len(a) {
			user = a[i+1]
			i++
		} else {
			rest = append(rest, a[i])
		}
	}
	if len(rest) < 1 {
		return fmt.Errorf("usage: localsites import databases <source> | import database <source> <name>")
	}
	pw := os.Getenv("LOCALSITES_SOURCE_PASSWORD")
	if pw == "" {
		fmt.Fprintf(os.Stderr, "MySQL password for %s on %s: ", user, rest[0])
		pw = readLine()
	}
	p := map[string]any{"source": rest[0], "user": user, "password": pw}
	switch a[0] {
	case "databases":
		return show(c, "import.databases", p, printJSON)
	case "database":
		if len(rest) < 2 {
			return fmt.Errorf("usage: localsites import database <source> <name>")
		}
		p["name"] = rest[1]
		return show(c, "import.database", p, printReport)
	}
	return fmt.Errorf("unknown import command %q", a[0])
}

/* ---------------------------------------------------------------- output */

func show(c *api.Client, method string, params any, pretty func([]byte) error) error {
	b, err := c.Call(method, params)
	if err != nil {
		return err
	}
	if jsonOut || pretty == nil {
		var v any
		_ = json.Unmarshal(b, &v)
		out, _ := json.MarshalIndent(v, "", "  ")
		fmt.Println(string(out))
		return nil
	}
	return pretty(b)
}

func printJSON(b []byte) error {
	var v any
	_ = json.Unmarshal(b, &v)
	out, _ := json.MarshalIndent(v, "", "  ")
	fmt.Println(string(out))
	return nil
}

func printNotices(b []byte) error {
	var v struct {
		Notices []struct {
			Time              time.Time
			Kind, Title, Text string
			Read              bool
		}
		Unread     int
		QuietUntil *time.Time `json:"quiet_until"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	if v.QuietUntil != nil {
		fmt.Printf("Do Not Disturb until %s\n\n", v.QuietUntil.Local().Format("Mon 15:04"))
	}
	if len(v.Notices) == 0 {
		fmt.Println("No notifications.")
		return nil
	}
	for i, n := range v.Notices {
		if i == 30 {
			fmt.Printf("… and %d older\n", len(v.Notices)-30)
			break
		}
		mark := " "
		if !n.Read {
			mark = "•"
		}
		fmt.Printf("%s %s  %-8s %s", mark, n.Time.Local().Format("Jan 02 15:04"), n.Kind, n.Title)
		if n.Text != "" {
			fmt.Printf(" (%s)", n.Text)
		}
		fmt.Println()
	}
	fmt.Printf("\n%d unread\n", v.Unread)
	return nil
}

func printApps(b []byte) error {
	var r struct {
		Apps []struct {
			ID, Name, Kind string
		}
		Defaults map[string]string
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return err
	}
	for _, kind := range []string{"editor", "terminal", "git", "database", "browser", "files"} {
		var line []string
		for _, x := range r.Apps {
			if x.Kind != kind {
				continue
			}
			n := x.Name + " (" + x.ID + ")"
			if r.Defaults[kind] == x.ID {
				n += " ← default"
			}
			line = append(line, n)
		}
		if len(line) == 0 {
			continue
		}
		fmt.Printf("%-9s %s\n", kind, strings.Join(line, ", "))
	}
	for _, kind := range []string{"editor", "terminal"} {
		switch d := r.Defaults[kind]; d {
		case "":
			fmt.Printf("\nNo default %s chosen yet: localsites apps default %s <id>\n", kind, kind)
		case "ask":
			fmt.Printf("\nThe app asks which %s to use each time.\n", kind)
		}
	}
	return nil
}

func printLog(b []byte) error {
	var r struct{ Log []string }
	_ = json.Unmarshal(b, &r)
	for _, l := range r.Log {
		fmt.Println("•", l)
	}
	return nil
}

func printStatus(b []byte) error {
	var s engine.Status
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	w := table("SERVICE", "STATE", "DETAIL")
	fmt.Fprintf(w, "Front door\t%s\t%s\n", state(s.FrontUp), s.FrontDoor)
	fmt.Fprintf(w, "Apache\t%s\t%s\n", state(s.Apache.Running), s.Apache.LastErr)
	fmt.Fprintf(w, "MySQL 8.4\t%s\t%s\n", state(s.MySQL.Running), s.MySQL.LastErr)
	for _, p := range s.PHP {
		detail := fmt.Sprintf("%s · %d site(s)", p.Full, p.Sites)
		if p.Warning != "" {
			detail += " · " + p.Warning
		}
		fmt.Fprintf(w, "PHP %s\t%s\t%s\n", p.Version, state(p.Running), detail)
	}
	return w.Flush()
}

func printSites(b []byte) error {
	var sites []engine.SiteView
	if err := json.Unmarshal(b, &sites); err != nil {
		return err
	}
	w := table("", "PROJECT", "ADDRESS", "PHP", "WEB ROOT", "DATABASE")
	for _, s := range sites {
		on := "○"
		if s.Enabled {
			on = "●"
		}
		root := "/"
		if s.Docroot != "" {
			root = "/" + s.Docroot
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", on, s.Folder, "https://"+s.Domain, s.PHP, root, s.DBServer)
	}
	return w.Flush()
}

func printWorktrees(b []byte) error {
	var list []engine.WorktreeInfo
	if err := json.Unmarshal(b, &list); err != nil {
		return err
	}
	w := table("WORKTREE", "BRANCH", "ADDRESS", "FOLDER")
	for _, x := range list {
		fmt.Fprintf(w, "%s\t%s\thttps://%s\t%s\n", x.Folder, x.Branch, x.Domain, x.Path)
	}
	return w.Flush()
}

func printWorktreeStatus(b []byte) error {
	var list []engine.WorktreeState
	if err := json.Unmarshal(b, &list); err != nil {
		return err
	}
	w := table("WORKTREE", "BRANCH", "AHEAD/BEHIND", "CHANGED", "UNPUSHED", "STATE")
	for _, x := range list {
		state, unpushed := "", "-"
		switch {
		case x.Missing:
			state = "folder gone (prune)"
		case x.Error != "":
			state = "error: " + x.Error
		case x.Merged:
			state = "merged"
		}
		if x.Unpushed >= 0 {
			unpushed = fmt.Sprint(x.Unpushed)
		}
		fmt.Fprintf(w, "%s\t%s\t+%d/-%d vs %s\t%d\t%s\t%s\n", x.ID, x.Branch, x.Ahead, x.Behind, x.Base, x.Dirty, unpushed, state)
	}
	return w.Flush()
}

func printDBs(b []byte) error {
	var dbs []services.DBInfo
	if err := json.Unmarshal(b, &dbs); err != nil {
		return err
	}
	w := table("DATABASE", "TABLES", "SIZE", "USER")
	for _, d := range dbs {
		fmt.Fprintf(w, "%s\t%d\t%.1f MB\t%s\n", d.Name, d.Tables, d.SizeMB, d.Owner)
	}
	return w.Flush()
}

func printReport(b []byte) error {
	var r importers.Report
	if err := json.Unmarshal(b, &r); err != nil {
		return err
	}
	w := table("TABLE", "ROWS (SOURCE)", "ROWS (COPY)", "CHECK")
	for _, t := range r.Tables {
		check := "✓ identical"
		if !t.Match {
			check = "✗ " + t.Note
		}
		fmt.Fprintf(w, "%s\t%d\t%d\t%s\n", t.Table, t.SourceRows, t.DestRows, check)
	}
	w.Flush()
	if r.OK {
		fmt.Printf("\n✓ %s copied and verified in %s. Original untouched; its dump is kept at %s\n", r.Database, r.Duration, r.Backup)
	} else {
		fmt.Printf("\n✗ %s: some tables differ (see above). The original is untouched.\n", r.Database)
		return fmt.Errorf("verification failed for %s", r.Database)
	}
	return nil
}

func printSetup(b []byte) error {
	var v struct {
		Homebrew bool              `json:"homebrew"`
		Running  bool              `json:"running"`
		Step     string            `json:"step"`
		Log      string            `json:"log"`
		Results  map[string]string `json:"results"`
		Items    []struct {
			ID, Title, Why, Kind string
			Steps                []string
		} `json:"items"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	switch {
	case !v.Homebrew:
		fmt.Println("Homebrew isn't installed. Install it from the LocalSites app (Overview), or from https://brew.sh")
	case v.Running:
		fmt.Println("Working on it:", v.Step)
		fmt.Println("Progress:", v.Log)
		return nil
	case len(v.Items) == 0:
		fmt.Println("Nothing to install or repair.")
	}
	for _, it := range v.Items {
		fmt.Printf("%-8s %-14s %s\n", it.Kind, it.Title, it.Why)
		for _, s := range it.Steps {
			fmt.Println("           " + s)
		}
	}
	for id, r := range v.Results {
		if r != "ok" {
			fmt.Printf("last run: %s: %s\n", id, r)
		}
	}
	if len(v.Items) > 0 {
		fmt.Println("\nRun “localsites setup fix” to do all of it, or name ids (php@7.4).")
	}
	return nil
}

func printChecks(b []byte) error {
	var checks []engine.Check
	if err := json.Unmarshal(b, &checks); err != nil {
		return err
	}
	icons := map[string]string{"ok": "✓", "warn": "!", "fail": "✗", "skip": "-"}
	area, failed := "", 0
	for _, c := range checks {
		if c.Area != area {
			area = c.Area
			fmt.Printf("\n%s\n", area)
		}
		line := fmt.Sprintf("  %s %s", icons[c.Status], c.Name)
		if c.Detail != "" {
			line += "  " + c.Detail
		}
		fmt.Println(line)
		if c.Fix != "" && c.Status != "ok" {
			fmt.Println("      fix:", c.Fix)
		}
		if c.Status == "fail" {
			failed++
		}
	}
	if failed == 0 {
		fmt.Println("\nAll good.")
	} else {
		fmt.Printf("\n%d problem(s) found.\n", failed)
	}
	return nil
}

func printMCPConfig(self string) {
	b, _ := json.MarshalIndent(map[string]any{"mcpServers": map[string]any{"localsites": map[string]any{"command": self, "args": []string{"mcp"}}}}, "", "  ")
	fmt.Printf(`Connect AI agents to LocalSites (Model Context Protocol, stdio).

Claude Code:
  claude mcp add localsites -- %q mcp

Claude Desktop (claude_desktop_config.json), Cursor (.cursor/mcp.json), and most other clients:
%s

Agents can read everything and change ordinary project settings. Anything that stops sites, deletes
or exports data, edits .env files, or sets a start command or environment needs the user's approval
in the app. Tools that show or take passwords are off; add "--allow-secrets" after "mcp" to enable them.
`, self, b)
}

func table(cols ...string) *tabwriter.Writer {
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, strings.Join(cols, "\t"))
	return w
}

func state(on bool) string {
	if on {
		return "running"
	}
	return "stopped"
}

func yes(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func readLine() string {
	s, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	return strings.TrimRight(s, "\r\n")
}

func fail(err error) {
	if jsonOut {
		b, _ := json.Marshal(map[string]string{"error": err.Error()})
		fmt.Fprintln(os.Stderr, string(b))
	} else {
		fmt.Fprintln(os.Stderr, "localsites:", err)
	}
	os.Exit(1)
}

func usage() {
	fmt.Print(`LocalSites: local PHP/MySQL sites with real HTTPS domains.

  localsites status                      services and PHP versions
  localsites sites                       projects and their addresses
  localsites on|off <folder>             switch a project on or off
  localsites set <folder> php=8.5 domain=shop.test docroot=public db_server=localsites
  localsites use <php version> [folder]  set a project's PHP (default: the project you are in)
  localsites which-php [dir]             the PHP binary for a folder
  localsites shell-setup                 make "php" and "composer" in your terminal follow the project
  localsites logs apache|mysql|site-error|site-access|site-php [folder]
  localsites db list | create <name> | backup <name> | credentials <name>
  localsites import sources
  localsites import databases <source> [--user root]
  localsites import database <source> <name> [--user root]   copy + verify, original untouched
  localsites notices [read|clear|quiet <minutes|on|off>]   notifications LocalSites showed; Do Not Disturb
  localsites hide|unhide <folder>        stop listing and serving a project (its folder stays) / bring it back
  localsites rename <folder> <new name>  rename the project folder; settings, logs and address move along
  localsites trash <folder> --confirm <name>   move the project folder to the Trash (the database is kept)
  localsites new <name> --type laravel|wordpress|nextjs|php|static [--php 8.3] [--db]   make a project and show each step
  localsites new <name> --git <url> [--branch x] [--db]   clone a repository as a project
  localsites new --folder <path>         add a folder that already exists
  localsites worktree add <folder> <branch> [--from <base>] [--copy-db] [--no-env] [--no-install]
                                         a git worktree served at <branch>.<project address>; origin/x checks out a remote branch
  localsites worktree status <folder>    each worktree: ahead/behind, changed files, unpushed commits, merged
  localsites worktree remove <folder> [--force] [--delete-branch] [--delete-db]   remove a worktree and its site (branch and databases stay unless asked)
  localsites worktree prune <folder>     forget worktrees whose folders were deleted by hand
  localsites worktree ls [folder]        worktrees of a project (or of all projects)
  localsites open <folder> [app] [--remember]   open in your code editor (or terminal, browser, an app id)
  localsites apps [default editor|terminal <id>|ask|none]   installed apps; choose the default editor or terminal
  localsites settings [key=value ...]    show or change settings (php.memory_limit=256M, mysql_port=3308, ...)
  localsites folders [add <path> [label] [auto|flat|groups] | remove <label>]   projects folders
  localsites install <project>           install dependencies (composer / npm / pnpm / yarn / bun)
  localsites connect-db <folder> <db>    use a LocalSites database in a project (backs up .env first)
  localsites restore-env <folder>        undo the last change to .env
  localsites version                     version and what's new
  localsites doctor                      health check of everything, with fixes
  localsites setup [fix [id…]]           what's missing or broken in Homebrew (Apache, MySQL, PHP); fix installs and repairs it
  localsites check <folder>              test one project: DNS, PHP, database, HTTPS, certificate
  localsites connections [allow | remove <name or id>]   programs that may use LocalSites; allow answers the waiting ones in this terminal (Windows, Linux)
  "connections allow" shows that a terminal is open, not who types: it keeps out agents that follow the rules,
  not malware running as you. Allowing in the Mac app is signature-checked and stronger.
  localsites debug-bundle                zip of logs + configs (secrets removed) for bug reports
  localsites mcp [--allow-secrets]       MCP server for AI agents (stdio)
  localsites mcp config                  how to connect Claude Code, Claude Desktop, Cursor
  localsites apply | restart | stop
  localsites quit                        stop everything, including the background service
  localsites call <method> '<json>'      any API method (see: localsites methods)

Add --json to any command for machine-readable output.
`)
}
