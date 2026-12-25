// Package api is the local control API used by the desktop app, the CLI and AI agents.
//
// Transport: HTTP over a unix socket in the run dir (owner-only permissions, works on
// macOS, Linux and Windows 10+), plus a random token so a socket path leak alone is not enough.
// Every call is POST /v1/<method> with a JSON body and returns JSON.
package api

import (
	"context"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/localsites/localsites/internal/agentcfg"
	"github.com/localsites/localsites/internal/apps"
	"github.com/localsites/localsites/internal/dbclient"
	"github.com/localsites/localsites/internal/engine"
	"github.com/localsites/localsites/internal/importers"
	"github.com/localsites/localsites/internal/notices"
	"github.com/localsites/localsites/internal/paths"
	"github.com/localsites/localsites/internal/problems"
	lsruntime "github.com/localsites/localsites/internal/runtime"
	"github.com/localsites/localsites/internal/secrets"
	"github.com/localsites/localsites/internal/share"
	"github.com/localsites/localsites/internal/terminal"
	"github.com/localsites/localsites/internal/version"
)

// Version of the API; bump on breaking changes.
const Version = "1"

// Param is one input of an API method (also used to build MCP tool schemas).
type Param struct {
	Name        string   `json:"name"`
	Type        string   `json:"type"` // string | boolean | integer
	Description string   `json:"description"`
	Required    bool     `json:"required,omitempty"`
	Enum        []string `json:"enum,omitempty"`
}

// Method describes one API call (used for help, the CLI, and the MCP tool list).
type Method struct {
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Params      []Param `json:"params,omitempty"`
	Mutates     bool    `json:"mutates"`           // changes config or starts/stops things
	Destructive bool    `json:"destructive"`       // can take sites offline or lose work: agents must confirm
	Approve     bool    `json:"approve,omitempty"` // not destructive, but data leaves or code may run: agents must confirm too
	Sensitive   bool    `json:"sensitive"`         // takes or returns secrets
}

var (
	pConnID     = Param{Name: "id", Type: "string", Description: "Connection id, from data.connections", Required: true}
	pSchema     = Param{Name: "schema", Type: "string", Description: "Database (MySQL) or schema (PostgreSQL)"}
	pTable      = Param{Name: "table", Type: "string", Required: true}
	dataChanges = []Param{pConnID, pSchema, pTable,
		{Name: "updates", Type: "array", Description: "[{key: {column: value}, set: {column: value}}]"},
		{Name: "deletes", Type: "array", Description: "[{column: value}] identifying one row each"},
		{Name: "inserts", Type: "array", Description: "[{column: value}]"}}
	pFolder    = Param{Name: "folder", Type: "string", Description: "Project folder name, as listed by sites.list", Required: true}
	pDB        = Param{Name: "name", Type: "string", Description: "Database name (letters, digits, _)", Required: true}
	pFile      = Param{Name: "file", Type: "string", Description: "Full path of a .sql, .sql.gz or .zip file", Required: true}
	pMode      = Param{Name: "mode", Type: "string", Description: "full (default), structure or data", Enum: []string{"full", "structure", "data"}}
	pOverwrite = Param{Name: "overwrite", Type: "boolean", Description: "Replace an existing file"}
	pNewName   = Param{Name: "new_name", Type: "string", Description: "Name of the new database", Required: true}
	pSource    = Param{Name: "source", Type: "string", Description: "Tool to import from", Required: true, Enum: []string{"mamp-pro", "mamp", "xampp"}}
	pSrcUser   = Param{Name: "user", Type: "string", Description: "MySQL user of the source tool (usually root)", Required: true}
	pSrcPass   = Param{Name: "password", Type: "string", Description: "MySQL password of the source tool (not stored)", Required: true}
)

var Methods = []Method{
	{Name: "status", Description: "Services, PHP versions, front door and import sources"},
	{Name: "sites.list", Description: "Every project folder with its address, PHP version, web root, database server and state"},
	{Name: "sites.update", Description: "Change a project's settings and apply them. Only the given fields change.", Mutates: true, Params: []Param{
		pFolder,
		{Name: "enabled", Type: "boolean", Description: "Switch the project on (serve it) or off"},
		{Name: "domain", Type: "string", Description: "Address, e.g. shop.test"},
		{Name: "php", Type: "string", Description: "PHP version X.Y, one of the installed versions in status.php"},
		{Name: "docroot", Type: "string", Description: "Web root relative to the project folder, e.g. public; empty for the folder itself"},
		{Name: "db_server", Type: "string", Description: "MySQL server that \"localhost\" connects to", Enum: []string{"localsites", "mamp"}},
		{Name: "database", Type: "string", Description: "Database owned by this project"},
		{Name: "kind", Type: "string", Description: "Override the detected type (empty = detect)", Enum: []string{"", "php", "laravel", "wordpress", "static", "nextjs", "node", "command", "docker", "other"}},
		{Name: "port", Type: "integer", Description: "Docker projects: the port the container publishes on 127.0.0.1"},
		{Name: "xdebug", Type: "boolean", Description: "Step debugging for this PHP project (Xdebug on port 9003)"},
		{Name: "web_server", Type: "string", Description: "Web server for PHP projects", Enum: []string{"apache", "nginx"}},
		{Name: "env_vars", Type: "object", Description: "Environment variables for the dev server (replaces the whole set; the project's .env file is not changed)"},
		{Name: "php_ini", Type: "object", Description: "php.ini overrides for this project only (replaces the whole set), e.g. {\"memory_limit\": \"512M\"}"},
		{Name: "command", Type: "string", Description: "Start command for custom projects; {port} is replaced, e.g. python manage.py runserver {port}"},
	}},
	{Name: "sites.context", Description: "Everything an agent needs about one project in one call: stack, address, PHP and web server, database, .env setting names (no values), git, problems and recent errors", Params: []Param{pFolder}},
	{Name: "sites.hide", Description: "Stop listing and serving a project. Its folder, files and database are not touched; sites.unhide brings it back", Mutates: true, Approve: true, Params: []Param{pFolder}},
	{Name: "sites.unhide", Description: "List and serve a hidden project again", Mutates: true, Params: []Param{pFolder}},
	{Name: "sites.hidden", Description: "Projects hidden from LocalSites, and where their folders are"},
	{Name: "sites.rename", Description: "Rename a project's folder (in the same place). Its settings and logs move along; its address follows the new name unless a custom one was set; the database keeps its name", Mutates: true, Approve: true,
		Params: []Param{pFolder, {Name: "new_name", Type: "string", Description: "New folder name", Required: true}}},
	{Name: "sites.trash", Description: "Move a project's folder to the Trash (it can be put back from there). The database is kept. The app and CLI only; agents can't", Mutates: true, Destructive: true,
		Params: []Param{pFolder, {Name: "name", Type: "string", Description: "The project's folder name again, to confirm", Required: true}}},
	{Name: "sites.takeover", Description: "Serve a project that Laravel Valet serves with LocalSites instead, at the same address (Valet's own config is not changed; switching off gives it back)", Mutates: true, Approve: true, Params: []Param{pFolder}},
	{Name: "sites.create", Description: "Create a new project folder with a starter PHP page (switched off until enabled)", Mutates: true,
		Params: []Param{{Name: "folder", Type: "string", Description: "New folder name (letters, numbers, - and _)", Required: true}}},
	{Name: "version", Description: "LocalSites version and the What's new feed"},
	{Name: "settings.get", Description: "All settings: projects folder, domains and ports, PHP defaults, MySQL, start at login"},
	{Name: "terminal.status", Description: "Whether php, composer and localsites are set up for the terminal, and whether their folder is on the login shell's PATH"},
	{Name: "domains.valet", Description: "Whether the .test addresses can move from Laravel Valet to LocalSites (to: localsites) or back (to: valet), and what that changes"},
	{Name: "domains.switch", Description: "Move the .test addresses from Laravel Valet to LocalSites' own web server and certificate, or back. Asks for the Mac password. The app only", Mutates: true, Params: []Param{{Name: "to", Type: "string", Required: true, Description: "localsites or valet"}}},
	{Name: "terminal.setup", Description: "Write php and composer shims that follow each project's PHP version, and a localsites link, into LocalSites' bin folder. Returns the export PATH line to add to a shell startup file (never edited)", Mutates: true},
	{Name: "settings.update", Description: "Change settings and apply them. Only the given fields change; errors name the field.", Mutates: true, Params: []Param{
		{Name: "sites_root", Type: "string", Description: "Folder that holds your projects"},
		{Name: "front_door", Type: "string", Description: "How *.test addresses are served", Enum: []string{"auto", "valet", "builtin"}},
		{Name: "apache_port", Type: "integer", Description: "Internal Apache port on 127.0.0.1"},
		{Name: "mysql_port", Type: "integer", Description: "LocalSites MySQL port on 127.0.0.1"},
		{Name: "http_port", Type: "integer", Description: "Built-in front door HTTP port"},
		{Name: "https_port", Type: "integer", Description: "Built-in front door HTTPS port"},
		{Name: "dns_port", Type: "integer", Description: "Built-in .test DNS port"},
		{Name: "default_php", Type: "string", Description: "PHP version for new projects (empty = newest)"},
		{Name: "start_at_login", Type: "boolean", Description: "Start LocalSites when you log in (macOS)"},
		{Name: "git_auto_fetch", Type: "boolean", Description: "Fetch every project's git remote every 10 minutes (default on; never pulls or changes files)"},
	}},
	{Name: "sites.connect_db", Approve: true, Description: "Point a project at a LocalSites database: backs up .env, writes the database's own login, switches MySQL to LocalSites", Mutates: true,
		Params: []Param{pFolder, {Name: "name", Type: "string", Description: "LocalSites database name", Required: true}}},
	{Name: "sites.restore_env", Approve: true, Description: "Undo LocalSites' last change to a project's .env: put back the last backup, and the MySQL server and database it used then", Mutates: true, Params: []Param{pFolder}},
	{Name: "sites.fix_app_url", Approve: true, Description: "Set APP_URL in a project's .env to its real address https://<domain> (the old .env is backed up; sites.restore_env undoes it)", Mutates: true, Params: []Param{pFolder}},
	{Name: "env.keys", Description: "The names in a project's .env, which ones are protected (kept out of the file by LocalSites) and which could be. Never the values", Params: []Param{pFolder}},
	{Name: "env.protect", Approve: true, Description: "Move the values of these .env names into LocalSites' encrypted store; the site still gets them, and the file no longer holds them", Mutates: true,
		Params: []Param{pFolder, {Name: "names", Type: "array", Description: "Names from env.keys", Required: true}, {Name: "clear_cache", Type: "boolean", Description: "Also delete Laravel's config cache, which holds the same values"}}},
	{Name: "env.unprotect", Sensitive: true, Description: "Put protected values back in .env (all of them without names). The app only", Mutates: true, Params: []Param{pFolder, {Name: "names", Type: "array", Description: "Names to put back"}}},
	{Name: "env.replace", Sensitive: true, Description: "Give a protected name a new value. The app only", Mutates: true,
		Params: []Param{pFolder, {Name: "name", Type: "string", Description: "The name", Required: true}, {Name: "new_key", Type: "string", Description: "The new value", Required: true}}},
	{Name: "data.connections", Description: "Database browser connections (MAMP PRO MySQL, LocalSites MySQL, saved MySQL/PostgreSQL/SQLite)"},
	{Name: "data.connection.save", Description: "Add or change a saved connection: {connection, password?}", Mutates: true, Sensitive: true, Approve: true, Params: []Param{
		{Name: "connection", Type: "object", Description: "id?, name, driver (mysql|postgres|sqlite), host, port, user, database, socket, file, read_only, ssh_host, ssh_port, ssl_mode", Required: true},
		{Name: "password", Type: "string", Description: "Saved in the keychain"}}},
	{Name: "data.connection.delete", Approve: true, Description: "Remove a saved connection (the database itself is not touched)", Mutates: true, Params: []Param{{Name: "id", Type: "string", Description: "Connection id", Required: true}}},
	{Name: "data.password", Description: "Remember the password for a connection: {id, password}", Mutates: true, Sensitive: true, Params: []Param{pConnID, {Name: "password", Type: "string", Required: true}}},
	{Name: "data.readonly", Description: "Turn writing off (read_only=true) or on for a connection", Mutates: true, Destructive: true,
		Params: []Param{{Name: "id", Type: "string", Description: "Connection id", Required: true}, {Name: "read_only", Type: "boolean", Description: "true = block all changes", Required: true}}},
	{Name: "data.test", Description: "Check a connection works and show the server version", Params: []Param{{Name: "id", Type: "string", Description: "Connection id", Required: true}}},
	{Name: "data.schemas", Description: "Databases (MySQL) or schemas (PostgreSQL) on a connection", Params: []Param{{Name: "id", Type: "string", Description: "Connection id", Required: true}}},
	{Name: "data.tables", Description: "Tables and views with row estimates and sizes", Params: []Param{{Name: "id", Type: "string", Description: "Connection id", Required: true}, {Name: "schema", Type: "string", Description: "Database or schema", Required: true}}},
	{Name: "data.structure", Description: "Columns and indexes of a table", Params: []Param{{Name: "id", Type: "string", Description: "Connection id", Required: true}, {Name: "schema", Type: "string", Description: "Database or schema", Required: true}, {Name: "table", Type: "string", Description: "Table", Required: true}}},
	{Name: "data.rows", Description: "Rows of a table, paged, sorted and filtered (read-only)", Sensitive: true, Params: []Param{pConnID, pSchema, pTable,
		{Name: "limit", Type: "integer"}, {Name: "offset", Type: "integer"}, {Name: "order_by", Type: "string"}, {Name: "desc", Type: "boolean"},
		{Name: "filters", Type: "array", Description: "[{column, op (eq|ne|contains|starts|gt|lt|null|notnull), value}]"}}},
	{Name: "data.query", Description: "Run one SQL statement. Before one that can change data, LocalSites' own databases are backed up (see db.backups and pg.backups). Read-only unless the connection allows changes and allow_write is true", Mutates: true, Destructive: true, Sensitive: true, Params: []Param{pConnID, pSchema,
		{Name: "sql", Type: "string", Required: true}, {Name: "allow_write", Type: "boolean"}}},
	{Name: "data.preview", Description: "Show the SQL that saving staged row edits would run", Sensitive: true, Params: dataChanges},
	{Name: "data.save", Description: "Save staged row edits in one transaction, after a backup of LocalSites' own databases (each update/delete must match exactly one row)", Mutates: true, Destructive: true, Sensitive: true, Params: dataChanges},
	{Name: "git.status", Description: "A project's branch, upstream, ahead/behind and changed files", Params: []Param{pFolder}},
	{Name: "git.hosting", Description: "Open pull requests and recent CI runs for the project's current branch (GitHub, through the gh CLI's login)", Params: []Param{pFolder}},
	{Name: "git.branches", Description: "Local and remote branches of a project", Params: []Param{pFolder}},
	{Name: "git.log", Description: "Commit graph of a project (all branches)", Params: []Param{pFolder, {Name: "lines", Type: "integer", Description: "How many commits (default 80)"}}},
	{Name: "git.push", Description: "Push the current branch. A branch without an upstream is published to origin. A refused push (the remote has newer commits) returns rejected: true", Mutates: true, Approve: true, Params: []Param{pFolder, {Name: "set_upstream", Type: "boolean", Description: "Publish the branch and track it (done anyway when it has no upstream)"}}},
	{Name: "git.commit", Description: "Commit changes with a message. files (paths in the project) limits it; empty means every change, new files included", Mutates: true, Approve: true, Params: []Param{pFolder, {Name: "message", Type: "string", Required: true}, {Name: "files", Type: "array", Description: "Paths to commit; empty = all"}}},
	{Name: "git.stash", Description: "Stash uncommitted changes, new files too", Mutates: true, Params: []Param{pFolder, {Name: "message", Type: "string"}}},
	{Name: "git.stash_pop", Description: "Restore the newest stash. Returns conflicts: true when it didn't apply cleanly", Mutates: true, Params: []Param{pFolder}},
	{Name: "git.stash_list", Description: "Stashes of a project", Params: []Param{pFolder}},
	{Name: "git.discard", Description: "Throw away uncommitted changes of the given files (new files are deleted). Can't be undone", Mutates: true, Destructive: true, Params: []Param{pFolder, {Name: "files", Type: "array", Description: "Paths to discard", Required: true}}},
	{Name: "git.diff", Description: "One file's uncommitted changes as text (capped at 200 KB)", Sensitive: true, Params: []Param{pFolder, {Name: "file", Type: "string", Required: true}}},
	{Name: "services.restart", Description: "Restart one service and leave the others running", Mutates: true, Destructive: true, Params: []Param{{Name: "service", Type: "string", Description: "apache, nginx, mysql, php-<version> (e.g. php-8.4) or an add-on id", Required: true}}},
	{Name: "services.stop", Description: "Stop one service and leave the others running. Nothing is saved: the next apply, or a project that needs MySQL, starts it again", Mutates: true, Destructive: true, Params: []Param{{Name: "service", Type: "string", Description: "apache, nginx, mysql, php-<version> (e.g. php-8.4) or an add-on id", Required: true}}},
	{Name: "git.fetch", Description: "Fetch from all remotes (never changes files)", Mutates: true, Params: []Param{pFolder}},
	{Name: "git.pull", Description: "Fast-forward the current branch. With uncommitted changes it returns needs_stash: true unless stash is true (then it stashes, pulls and restores them). Diverged branches are refused", Mutates: true, Params: []Param{pFolder, {Name: "stash", Type: "boolean", Description: "Stash, pull, then restore uncommitted changes"}}},
	{Name: "git.checkout", Description: "Switch branch (refused with uncommitted changes)", Mutates: true, Params: []Param{pFolder, {Name: "name", Type: "string", Description: "Branch, e.g. main or origin/feature", Required: true}}},
	{Name: "git.pull_requests", Description: "Open pull requests of the project's GitHub repository (through the gh CLI's login): number, title, url, author and isCrossRepository (from a fork)", Params: []Param{pFolder}},
	{Name: "worktree.list", Description: "A project's git worktrees; each one is its own site at <branch>.<project address>", Params: []Param{pFolder}},
	{Name: "worktree.status", Description: "The git state of each worktree of a project (folder: the project or one of its worktrees): id, branch, path, domain, url, enabled, ahead/behind the project's current branch (base), dirty (changed files) and dirty_files (first 20), unpushed (-1 without an upstream), merged (in base and clean), last_commit, created_by, missing (folder deleted: worktree.prune forgets it) and error. Runs git, so it takes a moment", Params: []Param{pFolder}},
	{Name: "worktree.branches", Description: "Branches a worktree can be made for: {current, branches:[{name, ref, remote, current, has_local, worktree, subject, when}]}. name drops origin/ from remote branches; ref is what worktree.add takes. Remote branches are as of the last git fetch (this doesn't fetch)", Params: []Param{pFolder}},
	{Name: "worktree.add", Description: "Check a branch out into a new git worktree (<projects folder>/.worktrees/<project>/<branch>) and serve it at <branch>.<project address> with the project's settings. A new branch starts at base (default: the current commit); a remote ref such as origin/feature-x gets a local tracking branch. Returns {log, folder, url, steps:[{step, ok, detail}]} for worktree, env, database and install. The database is shared with the project unless database is \"copy\"", Mutates: true,
		Params: []Param{pFolder, {Name: "branch", Type: "string", Description: "Branch name (created when it doesn't exist) or a remote ref such as origin/feature-x. Leave out with pr"}, {Name: "base", Type: "string", Description: "Where a new branch starts, e.g. main"},
			{Name: "copy_env", Type: "boolean", Description: "Copy the project's .env with the worktree's own APP_URL (default true)"},
			{Name: "install", Type: "boolean", Description: "Install Composer or npm packages in the background when the project has them installed (default true)"},
			{Name: "database", Type: "string", Description: "share (default): use the project's database; copy: a copy named <database>_<branch> in LocalSites' MySQL or PostgreSQL, and .env points at it (a WordPress worktree gets its own wp-config.php and address)", Enum: []string{"share", "copy"}},
			{Name: "pr", Type: "integer", Description: "Instead of branch: the number of a GitHub pull request, checked out as pr-<number>. It may be a stranger's code, so unless enabled, copy_env and install are given as true it starts switched off, without .env or the project's environment variables, and without packages. Once it runs, it can read what the person can"},
			{Name: "enabled", Type: "boolean", Description: "Only with pr: switch it on at once (default false)"}}},
	{Name: "worktree.remove", Description: "Remove a git worktree: its folder and its site. Git refuses when there are uncommitted changes unless force is true. The branch and databases are kept unless delete_branch / delete_database are set", Mutates: true, Destructive: true,
		Params: []Param{pFolder, {Name: "force", Type: "boolean", Description: "Remove even with uncommitted changes (they are lost); delete an unmerged branch"},
			{Name: "delete_branch", Type: "boolean", Description: "Also delete the branch (git branch -d; -D with force)"},
			{Name: "delete_database", Type: "boolean", Description: "Also delete the database worktree.add copied for it (a backup is made first)"}}},
	{Name: "worktree.prune", Description: "Forget worktrees whose folders were deleted by hand: git worktree prune, and their saved settings", Mutates: true, Destructive: true, Params: []Param{pFolder}},
	{Name: "worktree.reset", Description: "Delete a worktree's own saved settings so it follows its project again (who made it and its database copy are kept). With field (e.g. php, domain, env_vars) only that setting follows the project again", Mutates: true, Params: []Param{pFolder, {Name: "field", Type: "string", Description: "One overridden setting to clear"}}},
	{Name: "git.branch", Description: "Create a branch from the current commit and switch to it", Mutates: true, Params: []Param{pFolder, {Name: "name", Type: "string", Description: "New branch name", Required: true}}},
	{Name: "share.list", Description: "Projects currently shared on the internet, with their public address and expiry"},
	{Name: "share.start", Description: "Put a running project on the internet through a free tunnel (Cloudflare quick tunnel or bore) for a limited time. Anyone with the address can open it; a password is recommended", Mutates: true, Destructive: true, Params: []Param{pFolder,
		{Name: "provider", Type: "string", Description: "Tunnel: cloudflared (Cloudflare quick tunnel), tunnl (tunnl.gg, needs only ssh) or bore", Enum: []string{"cloudflared", "tunnl", "bore"}},
		{Name: "password", Type: "string", Description: "Visitors must enter this password (any user name). Required unless no_password is true"},
		{Name: "no_password", Type: "boolean", Description: "Share without a password: anyone with the address can open it"},
		{Name: "minutes", Type: "integer", Description: "Stop sharing after this many minutes (default 60, max 1440)"}}},
	{Name: "share.stop", Description: "Stop sharing (the public address stops working immediately)", Mutates: true, Params: []Param{{Name: "id", Type: "string", Description: "Share id from share.list", Required: true}}},
	{Name: "share.extend", Description: "Give a share more time (up to 24 hours from when it started)", Mutates: true, Destructive: true,
		Params: []Param{{Name: "id", Type: "string", Description: "Share id from share.list", Required: true}, {Name: "minutes", Type: "integer", Description: "Extra minutes (default 30)"}}},
	{Name: "notices.list", Description: "Notifications LocalSites showed (crashes, finished installs, agent requests, shares ending, updates, problems), newest first, with the unread count and settings"},
	{Name: "notices.read", Description: "Mark a notification as read (id), or all of them (no id)", Mutates: true, Params: []Param{{Name: "id", Type: "string"}}},
	{Name: "notices.clear", Description: "Empty the notification list", Mutates: true},
	{Name: "notices.quiet", Description: "Do Not Disturb: notifications still go to the list but don't pop up. minutes: how long (-1 until turned off, 0 to turn it off)", Mutates: true,
		Params: []Param{{Name: "minutes", Type: "integer", Required: true}}},
	{Name: "notices.off", Description: "Choose which kinds of notification don't pop up (crash, install, setup, share, update, problem); agent requests always do", Mutates: true,
		Params: []Param{{Name: "kinds", Type: "array", Required: true}}},
	{Name: "share.install", Description: "Install a tunnel client with Homebrew (brew install cloudflared or bore-cli)", Mutates: true, Params: []Param{{Name: "provider", Type: "string", Required: true, Enum: []string{"cloudflared", "bore"}}}},
	{Name: "addons.list", Description: "Add-on services (Mailpit, Valkey, Redis, Memcached, PostgreSQL, Meilisearch, MinIO): installed, running, ports, and settings for Laravel, Node/Next.js, Django, Rails or any language"},
	{Name: "addons.update", Description: "Switch an add-on on or off, or change its port and options, then apply", Mutates: true, Params: []Param{
		{Name: "id", Type: "string", Description: "Add-on id", Required: true, Enum: []string{"mailpit", "valkey", "redis", "memcached", "postgres", "meilisearch", "minio"}},
		{Name: "enabled", Type: "boolean", Description: "Run it"},
		{Name: "port", Type: "integer", Description: "Port on 127.0.0.1 (SMTP port for Mailpit)"},
		{Name: "ui_port", Type: "integer", Description: "Mailpit inbox port"},
		{Name: "keep_mail", Type: "boolean", Description: "Mailpit: keep emails after a restart"},
		{Name: "persist", Type: "boolean", Description: "Valkey/Redis: save data to disk"},
		{Name: "memory_mb", Type: "integer", Description: "Memcached memory limit in MB"}}},
	{Name: "addons.install", Description: "Install an add-on with Homebrew in the background (brew install <formula>)", Mutates: true, Approve: true, Params: []Param{
		{Name: "id", Type: "string", Description: "Add-on id", Required: true, Enum: []string{"mailpit", "valkey", "redis", "memcached", "postgres", "meilisearch", "minio"}}}},
	{Name: "addons.test_mail", Description: "Send a test email through Mailpit", Mutates: true},
	{Name: "addons.flush", Description: "Empty a cache add-on (Valkey, Redis or Memcached). Cached data is lost", Mutates: true, Destructive: true, Params: []Param{
		{Name: "id", Type: "string", Description: "Add-on id", Required: true, Enum: []string{"valkey", "redis", "memcached"}}}},
	{Name: "activity", Description: "Recent changes made through the app, CLI and AI agents (newest first)"},
	{Name: "projects.probe_git", Description: "Check a git repository URL (https or ssh) without cloning: its branches and default branch, or why it can't be reached", Params: []Param{{Name: "url", Type: "string", Description: "https://..., git@host:path or ssh://...", Required: true}}},
	{Name: "projects.new", Description: "Make a project in the background: empty (a type: laravel, wordpress, nextjs, php, static), from a git repository, or from an existing folder. Downloads and runs code (composer, npm, git). Returns {id}; follow it with projects.new_status", Mutates: true, Approve: true, Params: []Param{
		{Name: "source", Type: "string", Description: "empty (default), git or folder", Enum: []string{"empty", "git", "folder"}},
		{Name: "kind", Type: "string", Description: "empty source: laravel, wordpress, nextjs, php or static", Enum: []string{"laravel", "wordpress", "nextjs", "php", "static"}},
		{Name: "git_url", Type: "string", Description: "git source: the repository URL"},
		{Name: "branch", Type: "string", Description: "git source: branch (default branch if empty)"},
		{Name: "folder_path", Type: "string", Description: "folder source: full path of the existing folder"},
		{Name: "name", Type: "string", Description: "Folder name of the project (git: the repository name if empty)"},
		{Name: "root_index", Type: "integer", Description: "Which projects folder (0 is the first)"},
		{Name: "php", Type: "string", Description: "PHP version X.Y (empty = picked for the type)"},
		{Name: "database", Type: "boolean", Description: "Make a database (WordPress always gets one)"},
		{Name: "wp_admin", Type: "object", Description: "WordPress: {user, email} of the admin; the password is generated and kept in the keychain"}}},
	{Name: "projects.new_status", Description: "Progress of projects.new: state (running, done, failed), steps with their state and detail, the address and a log tail", Params: []Param{{Name: "id", Type: "string", Description: "Job id from projects.new", Required: true}}},
	{Name: "projects.new_retry", Description: "Run a failed step of projects.new again, then carry on with the steps after it", Mutates: true, Approve: true, Params: []Param{
		{Name: "id", Type: "string", Description: "Job id from projects.new", Required: true},
		{Name: "step", Type: "string", Description: "Step id from projects.new_status", Required: true}}},
	{Name: "projects.wp_admin_password", Description: "The WordPress admin password made for a project. Only the person using LocalSites can read it, in the app or the CLI", Sensitive: true, Params: []Param{pFolder}},
	{Name: "sites.install", Description: "Install a project's dependencies in the background (composer or npm/pnpm/yarn/bun)", Mutates: true, Approve: true, Params: []Param{pFolder}},
	{Name: "sites.which_php", Description: "Which PHP a terminal command in a folder uses: the project holding it and its PHP binary (answers from a project list at most 2 seconds old; fast, for the php and composer shims)", Params: []Param{{Name: "dir", Type: "string", Required: true, Description: "An absolute folder path"}}},
	{Name: "sites.ready", Description: "Wait until a project's address answers, up to timeout_ms (at most 30000): {ready}. False when it is switched off or never came up", Params: []Param{pFolder,
		{Name: "timeout_ms", Type: "integer", Description: "How long to wait (default 15000, at most 30000)"}}},
	{Name: "sites.check", Description: "Test one project end to end: DNS, PHP pool, database socket, HTTPS response and certificate trust", Params: []Param{pFolder}},
	{Name: "setup.status", Description: "What LocalSites needs from Homebrew and isn't there or is broken (Apache, MySQL, Nginx, the PHP versions projects use), with the commands that fix each, and the progress of a running fix"},
	{Name: "setup.run", Description: "Install and repair everything setup.status lists (or only the given ids) in the background: Homebrew software, and on Macs without Valet the one-time .test domains and certificate setup (id \"domains\"). May ask for the Mac password once", Mutates: true, Approve: true, Params: []Param{
		{Name: "ids", Type: "array", Description: "Item ids from setup.status (formulas such as php@7.4); empty: all"}}},
	{Name: "setup.stop", Description: "Stop a running setup after the step it is on finishes. What is done stays done; setup.status says what is left. The app only", Mutates: true},
	{Name: "setup.homebrew", Description: "Download Homebrew's official installer, check Apple's notarization and open it. The app only", Mutates: true, Approve: true},
	{Name: "doctor", Description: "Full health check of LocalSites with a fix for each problem"},
	{Name: "attention", Description: "How many things need the person: folders waiting for macOS access, failed Doctor checks (from the last run) and running projects with a problem"},
	{Name: "logs", Description: "Last lines of a log", Params: []Param{
		{Name: "kind", Type: "string", Description: "Which log", Required: true, Enum: []string{"apache", "mysql", "site-error", "site-access", "site-php", "site-app", "site-install", "addon", "addon-install", "setup"}},
		{Name: "folder", Type: "string", Description: "Project folder (for site-* logs) or add-on id (for addon logs)"},
		{Name: "lines", Type: "integer", Description: "How many lines (default 300, max 5000)"},
	}},
	{Name: "apply", Description: "Regenerate configs and (re)start services as needed", Mutates: true},
	{Name: "restart", Description: "Stop and start Apache, PHP and MySQL (sites blink offline)", Mutates: true, Destructive: true},
	{Name: "stop", Description: "Stop all services (sites go offline)", Mutates: true, Destructive: true},
	{Name: "db.list", Description: "Databases in LocalSites MySQL 8.4 with sizes"},
	{Name: "db.create", Description: "Create a database with its own login limited to that database", Mutates: true, Params: []Param{pDB}},
	{Name: "db.renew_login", Approve: true, Description: "Give a LocalSites database login a new password (the old one stops working); optionally write it into a project's .env", Mutates: true,
		Params: []Param{pDB, {Name: "folder", Type: "string", Description: "Project folder whose .env gets the new login (optional)"}}},
	{Name: "db.backup", Description: "Write a compressed backup of a database and return its file path", Mutates: true, Params: []Param{pDB}},
	{Name: "db.credentials", Description: "Login (including password) for a project database", Sensitive: true, Params: []Param{pDB}},
	{Name: "db.export", Approve: true, Description: "Export a LocalSites MySQL database to a .sql or .sql.gz file (mode: full, structure or data)", Mutates: true, Params: []Param{pDB, pFile, pMode, pOverwrite}},
	{Name: "db.import", Description: "Load a .sql, .sql.gz or .zip file into a LocalSites MySQL database (a backup is made first)", Mutates: true, Destructive: true, Params: []Param{pDB, pFile}},
	{Name: "db.backups", Description: "Saved backups of a LocalSites MySQL database, newest first", Params: []Param{pDB}},
	{Name: "db.restore", Description: "Replace a database with one of its backups (what is there now is backed up first)", Mutates: true, Destructive: true, Params: []Param{pDB, pFile}},
	{Name: "db.duplicate", Description: "Copy a database (structure and data) into a new one with its own login", Mutates: true, Params: []Param{pDB, pNewName}},
	{Name: "db.empty", Description: "Remove every table from a database (backed up first); the database and login stay", Mutates: true, Destructive: true, Params: []Param{pDB}},
	{Name: "db.drop", Description: "Delete a database and its login (backed up first)", Mutates: true, Destructive: true, Params: []Param{pDB}},
	{Name: "pg.list", Description: "Databases in the PostgreSQL add-on with sizes"},
	{Name: "pg.create", Description: "Create a database in the PostgreSQL add-on", Mutates: true, Params: []Param{pDB}},
	{Name: "pg.export", Approve: true, Description: "Export a PostgreSQL add-on database to a .sql or .sql.gz file", Mutates: true, Params: []Param{pDB, pFile, pMode, pOverwrite}},
	{Name: "pg.import", Description: "Load a .sql, .sql.gz or .zip file into a PostgreSQL add-on database (backed up first)", Mutates: true, Destructive: true, Params: []Param{pDB, pFile}},
	{Name: "pg.backup", Description: "Write a compressed backup of a PostgreSQL add-on database and return its file path", Mutates: true, Params: []Param{pDB}},
	{Name: "pg.backups", Description: "Saved backups of a PostgreSQL add-on database, newest first", Params: []Param{pDB}},
	{Name: "pg.restore", Description: "Replace a PostgreSQL add-on database with one of its backups (what is there now is backed up first)", Mutates: true, Destructive: true, Params: []Param{pDB, pFile}},
	{Name: "pg.duplicate", Description: "Copy a PostgreSQL add-on database into a new one", Mutates: true, Params: []Param{pDB, pNewName}},
	{Name: "pg.empty", Description: "Remove every table from a PostgreSQL add-on database (backed up first)", Mutates: true, Destructive: true, Params: []Param{pDB}},
	{Name: "pg.drop", Description: "Delete a PostgreSQL add-on database (backed up first)", Mutates: true, Destructive: true, Params: []Param{pDB}},
	{Name: "data.export", Approve: true, Description: "Export a database (MySQL), schema (PostgreSQL) or SQLite file from a saved connection to a .sql or .sql.gz file. Only reads", Mutates: true, Params: []Param{
		{Name: "id", Type: "string", Description: "Connection id", Required: true}, {Name: "schema", Type: "string"}, pFile, pMode, pOverwrite}},
	{Name: "data.import", Description: "Load a .sql, .sql.gz or .zip file through a saved connection that allows changes (what is there is exported first)", Mutates: true, Destructive: true, Params: []Param{
		{Name: "id", Type: "string", Description: "Connection id", Required: true}, {Name: "schema", Type: "string"}, pFile}},
	{Name: "import.sources", Description: "Other local tools found on this computer (MAMP PRO, MAMP, XAMPP)"},
	{Name: "import.databases", Description: "List databases in another tool's MySQL", Sensitive: true, Params: []Param{pSource, pSrcUser, pSrcPass}},
	{Name: "import.database", Description: "Copy one database read-only from another tool into LocalSites and verify every row. Never overwrites.", Mutates: true, Approve: true, Sensitive: true,
		Params: []Param{pSource, pSrcUser, pSrcPass, pDB}},
	{Name: "debug.bundle", Description: "Zip logs, generated configs and a doctor report (secrets removed) for a bug report; returns the file path", Mutates: true},
	{Name: "open", Description: "Open a project in an app on this computer. Without app it opens the person's chosen code editor; if none is chosen the error lists the installed ones (ask the person which, then pass app and remember)", Params: []Param{pFolder,
		{Name: "app", Type: "string", Description: "\"editor\" or \"terminal\" for the person's chosen one (the default is editor), an app id from apps.list, or \"browser\" for the default browser"},
		{Name: "remember", Type: "boolean", Description: "Also make this app the default code editor or terminal"},
		{Name: "file", Type: "string", Description: "Open this file of the project in the editor instead of the folder: a path inside the project"}, {Name: "line", Type: "integer", Description: "With file: the line to go to"}}},
	{Name: "tools.adminer", Description: "Switch Adminer (web database tool, like phpMyAdmin) on or off at https://adminer.test. The first time, a pinned release is downloaded and checked. Switching it on needs the user's approval: LocalSites asks them in the app and waits up to 90 seconds", Mutates: true, Params: []Param{{Name: "enabled", Type: "boolean", Required: true}}},
	{Name: "mysql.root_password", Description: "Change the LocalSites MySQL root password (random and strong if none is given); kept in the keychain", Mutates: true, Destructive: true, Sensitive: true,
		Params: []Param{{Name: "password", Type: "string", Description: "New password (optional, at least 12 characters)"}}},
	{Name: "version.check", Description: "Check GitHub for a newer LocalSites release (reads only; nothing is installed)"},
	{Name: "update.status", Description: "Where an app update is: up to date, available (with signed release notes), downloading, ready, installing; and the version kept for switching back"},
	{Name: "update.check", Description: "Look for a newer signed release now (reads the public release list only; works even with automatic checks off)"},
	{Name: "update.download", Description: "Download, verify and unpack the available update in the background (nothing is installed yet)", Mutates: true},
	{Name: "update.install", Description: "Install the downloaded update: LocalSites quits, the app is swapped (the current one is kept for switching back) and it starts again. The app only", Mutates: true, Destructive: true, Params: []Param{
		{Name: "app_path", Type: "string", Description: "The running app's executable", Required: true}, {Name: "app_pid", Type: "integer", Required: true},
		{Name: "then", Type: "string", Required: true, Enum: []string{"open", "open-bg", "service"}}}},
	{Name: "update.rollback", Description: "Switch to the version kept from before the last update (same steps as update.install). The app only", Mutates: true, Destructive: true, Params: []Param{
		{Name: "app_path", Type: "string", Required: true}, {Name: "app_pid", Type: "integer", Required: true},
		{Name: "then", Type: "string", Required: true, Enum: []string{"open", "open-bg", "service"}}}},
	{Name: "problems.list", Description: "Things that went wrong on this Mac (crashes, services that stopped, failed updates and installs, app errors), newest first, and whether reports can be sent. Dismissed ones are hidden (their number is \"dismissed\"); dismissed: true lists them", Params: []Param{{Name: "dismissed", Type: "boolean", Description: "List the dismissed problems instead"}}},
	{Name: "problems.preview", Description: "Exactly what a problem report would contain, cleaned (no passwords, tokens, e-mails, user name; project names hashed)", Params: []Param{
		{Name: "id", Type: "string", Required: true}, {Name: "bundle", Type: "boolean", Description: "Include a cleaned debug bundle"}}},
	{Name: "problems.send", Description: "Send the cleaned report (the app only, after the person reviewed it)", Mutates: true, Params: []Param{
		{Name: "id", Type: "string", Required: true}, {Name: "bundle", Type: "boolean"}}},
	{Name: "problems.dismiss", Description: "Hide a problem (all when id is empty). It is kept for 30 days; problems.restore brings it back", Mutates: true, Params: []Param{{Name: "id", Type: "string"}}},
	{Name: "problems.restore", Description: "Bring a dismissed problem back into the list", Mutates: true, Params: []Param{{Name: "id", Type: "string", Required: true}}},
	{Name: "problems.ui", Description: "Record an error in the app's page (the app only)", Params: []Param{{Name: "message", Type: "string", Required: true}}},
	{Name: "storage.list", Description: "What LocalSites keeps on disk (databases, add-on data, backups, logs, .env backups) and the clean-ups available"},
	{Name: "storage.clean", Description: "Run one clean-up from storage.list (removes only files LocalSites created)", Mutates: true, Destructive: true, Params: []Param{{Name: "id", Type: "string", Required: true}}},
	{Name: "php.info", Description: "Each installed PHP version's extensions and whether Xdebug is installed"},
	{Name: "agents.list", Description: "AI agent apps on this Mac (Claude Desktop, Claude Code, Cursor, VS Code, Devin Desktop, Zed) and whether LocalSites is connected to each"},
	{Name: "agents.connect", Description: "Add LocalSites to an agent app's MCP settings (backs up the file first; only the localsites entry changes)", Mutates: true, Approve: true, Params: []Param{{Name: "id", Type: "string", Required: true}}},
	{Name: "agents.disconnect", Description: "Remove LocalSites from an agent app's MCP settings", Mutates: true, Approve: true, Params: []Param{{Name: "id", Type: "string", Required: true}}},
	{Name: "approvals.list", Description: "Requests from AI agents waiting for the user's approval in the app"},
	{Name: "uptime", Description: "For each switched-on project, the minutes it was served and down, hour by hour, for the last 24 hours"},
	{Name: "approvals.grants", Description: "Active 10-minute approvals: which caller may repeat which action on which project, and until when"},
	{Name: "approvals.revoke", Description: "End a 10-minute approval early (the app only)", Params: []Param{{Name: "id", Type: "string", Required: true}}},
	{Name: "connectors.list", Description: "Programs that have asked to use LocalSites, and whether each is allowed (the app only)"},
	{Name: "connectors.update", Description: "Allow or deny a program, let it read secrets without asking each time, or let it only look (the app only)", Mutates: true, Params: []Param{{Name: "id", Type: "string", Required: true}, {Name: "allowed", Type: "boolean"}, {Name: "secrets", Type: "boolean"}, {Name: "look", Type: "boolean"}}},
	{Name: "connectors.remove", Description: "Forget a program, so it asks again next time (the app only)", Mutates: true, Params: []Param{{Name: "id", Type: "string", Required: true}}},
	{Name: "connectors.changed", Description: "When LocalSites last found this list changed by something else and emptied it (the app only)"},
	{Name: "connectors.reset", Description: "Forget every program, so each asks again next time (the app only)", Mutates: true},
	{Name: "connections.allow", Description: "Let this program use LocalSites. It can then read your projects and ask for changes; risky changes still ask you each time"},
	{Name: "connections.waiting", Description: "Programs that were turned away and wait to be let in, for `localsites connections allow` (Windows, Linux)"},
	{Name: "connections.answer", Description: "Let a waiting program in, or drop it from the list (the command-line program only)", Params: []Param{{Name: "id", Type: "string", Required: true}, {Name: "allow", Type: "boolean", Required: true}}},
	{Name: "approvals.decide", Description: "Approve or deny a waiting request (the app only; agents can't)", Params: []Param{{Name: "id", Type: "string", Required: true}, {Name: "approve", Type: "boolean", Required: true}, {Name: "for_a_while", Type: "boolean", Description: "Also approve the same request from the same caller on the same project for 10 minutes (everyday actions only)"}}},
	{Name: "apps.list", Description: "Editors, terminals, git apps, database apps and browsers installed on this computer (for open), and the default editor and terminal the person chose"},
	{Name: "apps.default", Description: "Choose the default code editor or terminal for the Open buttons (app \"\" forgets the choice, \"ask\" asks every time). Only when the person asked for it", Mutates: true, Params: []Param{
		{Name: "kind", Type: "string", Required: true, Enum: []string{"editor", "terminal"}}, {Name: "app", Type: "string", Description: "App id from apps.list, \"ask\" or \"\"", Required: true}}},
	{Name: "db.open_in", Description: "Open a LocalSites database in TablePlus or Sequel Ace (host, port, user and database filled in; the password is not passed on the command line)", Params: []Param{pDB,
		{Name: "app", Type: "string", Required: true, Enum: []string{"tableplus", "sequelace"}}}},
	{Name: "quit", Description: "Stop all services and the LocalSites background service", Mutates: true, Destructive: true},
	{Name: "events.wait", Description: "Wait until something changes (services, projects, settings, shares, agent requests, updates), up to 25 seconds; returns the new version. Pass the version you have as since", Params: []Param{
		{Name: "since", Type: "integer", Description: "Version from the last call (0 the first time)"}}},
	{Name: "secrets.unlock", Description: "Hand the service the key to the saved passwords (the app only)", Params: []Param{{Name: "key", Type: "string", Required: true}, {Name: "fresh", Type: "boolean"}}},
	{Name: "secrets.lock", Description: "Make the service forget the key to the saved passwords (the app only)"},
	{Name: "methods", Description: "This list"},
}

// FindMethod returns the method description by name.
func FindMethod(name string) (Method, bool) {
	for _, m := range Methods {
		if m.Name == name {
			return m, true
		}
	}
	return Method{}, false
}

/* ----------------------------------------------------------------- server */

type Server struct {
	E        *engine.Engine
	activity activityLog
	Quit     chan struct{} // closed when a client asks the service to shut down
	token    string
	srv      *http.Server
	pending  approvals
	connOnce sync.Once
	conns    *connectors
	appSeen  atomic.Int64          // when the app last called (unix nanoseconds)
	Identify func(net.Conn) Caller // who is on a connection (default: ask the system); tests may use NoGate
}

func socketPath(p paths.Paths) string { return p.Socket("api") }
func tokenPath(p paths.Paths) string  { return filepath.Join(p.Run, "api.token") }

// Listen starts serving on the socket (removing a stale one).
func (s *Server) Listen() error {
	p := s.E.P
	if c, err := net.DialTimeout("unix", socketPath(p), 300*time.Millisecond); err == nil {
		c.Close()
		return errors.New("LocalSites is already running")
	}
	_ = os.Remove(socketPath(p))
	s.pending.onChange = s.E.Changes.Bump
	s.pending.onNotice = func(title, text, id string) {
		s.E.Notify(notices.Notice{Kind: notices.KindAgent, Title: title, Text: text, Ref: id, Open: "approval:" + id})
	}
	s.pending.onDone = s.E.ReadNoticesAbout
	s.pending.onMissed = func(title, text string) {
		s.E.KeepNotice(notices.Notice{Kind: notices.KindAgent, Title: title, Text: text})
	}
	s.token = secrets.Generate(40)
	if err := os.WriteFile(tokenPath(p), []byte(s.token), 0o600); err != nil {
		return err
	}
	ln, err := net.Listen("unix", socketPath(p))
	if err != nil {
		return err
	}
	_ = os.Chmod(socketPath(p), 0o600)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/{method}", s.handle)
	s.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second,
		// who is on the other end, checked once per connection (see callerTrust)
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			who := identify
			if s.Identify != nil {
				who = s.Identify
			}
			return context.WithValue(context.WithValue(ctx, peerKey{}, peerIsSelf(c)), callerKey{}, who(c))
		}}
	go s.srv.Serve(ln)
	return nil
}

func (s *Server) Close() {
	if s.srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = s.srv.Shutdown(ctx)
	}
	_ = os.Remove(socketPath(s.E.P))
	_ = os.Remove(tokenPath(s.E.P))
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if subtle.ConstantTimeCompare([]byte(got), []byte(s.token)) != 1 {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "unauthorized"})
		return
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	method := r.PathValue("method")
	client := r.Header.Get("X-LocalSites-Client")
	proven, _ := r.Context().Value(peerKey{}).(bool)
	trusted, askable := callerTrust(client, proven, canProveApp())
	if client == "app" && trusted {
		s.appSeen.Store(time.Now().UnixNano())
	}
	if client == "app" && !trusted {
		client = "unproven-app" // said it was the app, but isn't LocalSites signed like this service
	}
	// Every connection that isn't the app passes the gate first (the context always has the program, set for
	// each connection in Listen; calls made without a connection, as in tests, are not gated).
	agent, found := agentName(r.Header.Get("X-LocalSites-Agent")), false
	who, gated := r.Context().Value(callerKey{}).(Caller)
	// "methods" is the fixed list of requests, no data: every client asks it first, before it says who it is
	// the command-line program, proven by its file, may list and answer who waits (it is how the person lets a program in)
	terminal := terminalAnswer(client, proven, method)
	// "php" in a terminal is our own helper asking which PHP a folder uses: harmless, and whatever runs php
	// (an editor, a cron job, Valet) must not wait for an answer in the app
	shim := proven && method == "sites.which_php"
	gated = gated && !trusted && !terminal && !shim && who.ID != unsupportedCaller.ID && method != "methods"
	var gateErr error
	var rec Connector
	if gated {
		agent, rec, gateErr = s.gate(who, r.Context().Done())
		found = true
	}
	m, known := FindMethod(method)
	// secrets go only to programs the person allowed to have them; others ask each time
	secretsAsk := gated && gateErr == nil && known && m.Sensitive && !rec.Secrets
	start := time.Now()
	var res any
	var err error
	switch {
	case gateErr != nil:
		err = gateErr
	case gated && rec.Look && (!known || m.Mutates || method == "open" || method == "db.open_in"): // the last two start a program
		err = fmt.Errorf("%s may only look, so LocalSites didn't do this and didn't ask. The person using LocalSites can change that in Settings → Connections", rec.Name)
	case method == "connections.allow":
		err = errors.New("this isn't a request: LocalSites asks it by itself when a new program connects")
	case method == "connectors.list" || method == "connectors.update" || method == "connectors.remove" || method == "connectors.reset" || method == "connectors.changed":
		if !trusted {
			err = errors.New("only the person using LocalSites can change which programs may use it, in the app")
			break
		}
		var d struct {
			ID      string `json:"id"`
			Allowed *bool  `json:"allowed"`
			Secrets *bool  `json:"secrets"`
			Look    *bool  `json:"look"`
		}
		_ = json.Unmarshal(body, &d)
		switch method {
		case "connectors.list":
			res = s.conn().list()
		case "connectors.changed":
			res = map[string]any{"at": s.conn().changedAt()}
		case "connectors.update":
			err = s.conn().update(d.ID, d.Allowed, d.Secrets, d.Look)
			res = map[string]any{"ok": err == nil}
		case "connectors.reset":
			err = s.conn().reset()
			res = map[string]any{"ok": err == nil}
		default:
			err = s.conn().remove(d.ID)
			res = map[string]any{"ok": err == nil}
		}
	case method == "connections.waiting" || method == "connections.answer":
		if !trusted && !terminal {
			err = errors.New("only the person using LocalSites can answer this, with `localsites connections allow` in a terminal")
			break
		}
		if method == "connections.waiting" {
			res = s.conn().waitList()
			break
		}
		var d struct {
			ID    string `json:"id"`
			Allow bool   `json:"allow"`
		}
		_ = json.Unmarshal(body, &d)
		w, ok := s.conn().takeWaiting(d.ID)
		if !ok {
			err = errors.New("that program isn't waiting any more; run the command again")
			break
		}
		if d.Allow { // the name and path are the service's own, from when the program knocked
			err = s.conn().decide(Caller{ID: w.ID, Name: w.Name, Path: w.Path}, true)
		}
		s.recordTerminalAnswer(w.Name, d.Allow, err)
		res = map[string]any{"ok": err == nil}
	case !trusted && (method == "env.unprotect" || method == "env.replace"): // also for a command in a terminal: a key must not pass through one
		err = errors.New("only the person using LocalSites can do this with protected keys, in the app")
	case !trusted && method == "domains.switch":
		err = errors.New("only the person using LocalSites can do this, in the app")
	case !trusted && !plainFields(body):
		err = errors.New("field names must be written as documented, in lower case")
	case !trusted && withoutBackup(body):
		err = errors.New("only the person using LocalSites can change data without a backup, in the app")
	case method == "secrets.unlock" || method == "secrets.lock":
		if !(client == "app" && proven && canProveApp()) {
			err = errors.New("only the signed LocalSites app can do this")
			break
		}
		res, err = s.vaultCall(method, body)
	case method == "events.wait":
		var w struct {
			Since uint64 `json:"since"`
		}
		_ = json.Unmarshal(body, &w)
		res = map[string]uint64{"version": s.E.Changes.Wait(r.Context().Done(), w.Since, 25*time.Second)}
	case method == "approvals.list":
		res = s.pending.list()
	case method == "approvals.grants":
		res = s.pending.activeGrants()
	case method == "approvals.revoke":
		if !trusted {
			err = errors.New("only the person using LocalSites can end approvals, in the app")
			break
		}
		var d struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(body, &d)
		err = s.pending.revoke(d.ID)
		res = map[string]any{"ok": err == nil}
	case method == "approvals.decide":
		if !trusted {
			err = errors.New("only the person using LocalSites can approve requests, in the app")
			break
		}
		var d struct {
			ID        string `json:"id"`
			Approve   bool   `json:"approve"`
			ForAWhile bool   `json:"for_a_while"` // the same request, same caller, same project: 10 minutes
		}
		_ = json.Unmarshal(body, &d)
		err = s.pending.decide(d.ID, d.Approve, d.ForAWhile)
		res = map[string]any{"ok": err == nil}
	case !trusted && !askable && (method == "update.install" || method == "update.rollback"):
		err = errors.New("only the person using LocalSites can install updates, from the app")
	case !trusted && !askable && method == "sites.trash":
		err = errors.New("only the person using LocalSites can move projects to the Trash, from the app or the CLI")
	case !trusted && !askable && method == "projects.wp_admin_password":
		err = errors.New("only the person using LocalSites can read the WordPress admin password, from the app or the CLI")
	case !trusted && !askable && method == "setup.stop":
		err = errors.New("only the person using LocalSites can stop setup, from the app")
	case !trusted && !askable && method == "setup.homebrew":
		err = errors.New("only the person using LocalSites can install Homebrew, from the app")
	case !trusted && !askable && (method == "problems.send" || method == "problems.ui"):
		err = errors.New("only the person using LocalSites can send problem reports, from the app")
	case needsApproval(trusted, method, body) || secretsAsk || !trusted && s.changesPullRequest(method, body) || askable && personOnly(method):
		if err = s.pending.ask(found, method, client, agent, body, r.Context().Done()); err == nil {
			res, err = s.call(method, creator(client, agent), body)
		}
	default:
		res, err = s.call(method, creator(client, agent), body)
	}
	if known && m.Mutates {
		s.E.Changes.Bump() // tell waiting clients (the app, the menu bar) to refresh
	}
	s.record(client, agent, found, method, body, err, time.Since(start))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		out := map[string]any{"error": err.Error()}
		var fe engine.FieldErrors
		if errors.As(err, &fe) {
			out["fields"] = fe // lets the UI show each message next to its field
		}
		_ = json.NewEncoder(w).Encode(out)
		return
	}
	_ = json.NewEncoder(w).Encode(res)
}

// vaultCall hands the app's key to the password store, or takes it back. The key lives only in this call.
func (s *Server) vaultCall(method string, body []byte) (any, error) {
	u, ok := s.E.Secrets.(secrets.Unlocker)
	if !ok {
		return nil, errors.New("this build keeps passwords another way")
	}
	if method == "secrets.lock" {
		u.Lock()
		return map[string]any{"ok": true}, nil
	}
	var d struct {
		Key   string `json:"key"`
		Fresh bool   `json:"fresh"`
	}
	err := json.Unmarshal(body, &d)
	key, herr := hex.DecodeString(d.Key)
	d.Key = ""
	defer clear(key)
	if err != nil || herr != nil {
		return nil, errors.New("bad key")
	}
	if err := u.Unlock(key, d.Fresh); err != nil {
		return nil, errors.New("the key was refused")
	}
	go s.E.SecretsUnlocked()
	return map[string]any{"ok": true}, nil
}

type args struct {
	Dir            string   `json:"dir"` // sites.which_php
	Folder         string   `json:"folder"`
	TimeoutMS      int      `json:"timeout_ms"`
	To             string   `json:"to"`
	Name           string   `json:"name"`
	Kind           string   `json:"kind"`
	Lines          int      `json:"lines"`
	Source         string   `json:"source"`
	User           string   `json:"user"`
	Password       string   `json:"password"`
	App            string   `json:"app"`
	ID             string   `json:"id"`
	Schema         string   `json:"schema"`
	Table          string   `json:"table"`
	Provider       string   `json:"provider"`
	Minutes        int      `json:"minutes"`
	NoPassword     bool     `json:"no_password"`
	AppPath        string   `json:"app_path"`
	File           string   `json:"file"`
	Mode           string   `json:"mode"`
	Overwrite      bool     `json:"overwrite"`
	NewName        string   `json:"new_name"`
	NoBackup       bool     `json:"no_backup"`
	AppPID         int      `json:"app_pid"`
	Then           string   `json:"then"`
	Bundle         bool     `json:"bundle"`
	Message        string   `json:"message"`
	IDs            []string `json:"ids"`
	Dismissed      bool     `json:"dismissed"`
	Remember       bool     `json:"remember"`
	Kinds          []string `json:"kinds"`
	Branch         string   `json:"branch"`
	Base           string   `json:"base"`
	Force          bool     `json:"force"`
	CopyEnv        *bool    `json:"copy_env"`
	PR             int      `json:"pr"`
	Install        *bool    `json:"install"`
	DeleteBranch   bool     `json:"delete_branch"`
	DeleteDatabase bool     `json:"delete_database"`
	Files          []string `json:"files"`
	SetUpstream    bool     `json:"set_upstream"`
	Names          []string `json:"names"`
	ClearCache     bool     `json:"clear_cache"`
	NewKey         string   `json:"new_key"`
	Line           int      `json:"line"`
	Stash          bool     `json:"stash"`
	Service        string   `json:"service"`
	Field          string   `json:"field"`
	URL            string   `json:"url"`
	Step           string   `json:"step"`
	engine.SitePatch
}

// call runs one method; who is the agent app's name, else the client id (recorded on what it creates).
func (s *Server) call(method, who string, body []byte) (any, error) {
	if method == "projects.new" { // its "database" is a boolean, unlike the args struct's
		var r engine.NewProjectRequest
		if err := json.Unmarshal(body, &r); err != nil {
			return nil, fmt.Errorf("bad JSON: %w", err)
		}
		id, err := s.E.NewProject(r)
		return map[string]string{"id": id}, err
	}
	var a args
	if len(body) > 0 {
		if err := json.Unmarshal(body, &a); err != nil {
			return nil, fmt.Errorf("bad JSON: %w", err)
		}
	}
	e := s.E
	switch method {
	case "methods":
		return Methods, nil
	case "doctor":
		checks := e.Doctor()
		e.NoteDoctor(checks)
		return checks, nil
	case "attention":
		return e.Attention(), nil
	case "sites.check":
		return e.CheckSite(a.Folder), nil
	case "sites.which_php":
		if !filepath.IsAbs(a.Dir) {
			return nil, errors.New("dir must be an absolute path")
		}
		return e.WhichPHP(a.Dir), nil
	case "sites.ready":
		wait := 15 * time.Second
		if a.TimeoutMS > 0 {
			wait = time.Duration(a.TimeoutMS) * time.Millisecond
		}
		ok, err := e.WaitSiteServed(a.Folder, wait)
		return map[string]bool{"ready": ok}, err
	case "debug.bundle":
		f, err := e.DebugBundle()
		return map[string]string{"file": f}, err
	case "quit":
		if s.Quit != nil {
			go func() { time.Sleep(200 * time.Millisecond); close(s.Quit) }()
		}
		return map[string]string{"status": "stopping"}, nil
	case "uptime":
		return s.E.Uptime(), nil
	case "status":
		return e.Status(), nil
	case "sites.list":
		return e.Sites(), nil
	case "sites.create":
		return e.CreateSite(a.Folder)
	case "projects.probe_git":
		return e.GitProbe(a.URL)
	case "projects.new_status":
		return e.NewProjectStatus(a.ID)
	case "projects.new_retry":
		return map[string]bool{"ok": true}, e.NewProjectRetry(a.ID, a.Step)
	case "projects.wp_admin_password":
		pw, err := e.WPAdminPassword(a.Folder)
		return map[string]string{"password": pw}, err
	case "sites.install":
		log, err := e.InstallDeps(a.Folder)
		return map[string]string{"log": log}, err
	case "activity":
		return s.activity.list(), nil
	case "data.connections":
		return e.Data.List(), nil
	case "data.connection.save":
		var p struct {
			Connection dbclient.Conn `json:"connection"`
			Password   *string       `json:"password"`
		}
		if err := json.Unmarshal(body, &p); err != nil {
			return nil, fmt.Errorf("bad JSON: %w", err)
		}
		return e.Data.Save(p.Connection, p.Password)
	case "data.connection.delete":
		return map[string]bool{"ok": true}, e.Data.Delete(a.ID)
	case "data.password":
		return map[string]bool{"ok": true}, e.Data.SetPassword(a.ID, a.Password)
	case "data.readonly":
		var p struct {
			ID       string `json:"id"`
			ReadOnly bool   `json:"read_only"`
		}
		_ = json.Unmarshal(body, &p)
		return map[string]bool{"ok": true}, e.Data.SetReadOnly(p.ID, p.ReadOnly)
	case "data.test":
		return e.Data.Test(a.ID)
	case "data.schemas":
		return e.Data.Schemas(a.ID)
	case "data.tables":
		return e.Data.Tables(a.ID, a.Schema)
	case "data.structure":
		return e.Data.Structure(a.ID, a.Schema, a.Table)
	case "data.rows":
		var r dbclient.RowsRequest
		_ = json.Unmarshal(body, &r)
		return e.Data.Rows(a.ID, r)
	case "share.list":
		return e.Shares.List(), nil
	case "share.start":
		if a.Provider == "" { // the best installed one (tunnl.gg needs only ssh, so there always is one)
			for _, p := range share.Providers {
				if _, ok := p.Binary(); ok && p.HTTPS {
					a.Provider = p.ID
					break
				}
			}
		}
		return e.StartShare(a.Folder, a.Provider, a.Password, a.Minutes, a.NoPassword)
	case "share.stop":
		if !e.Shares.Stop(a.ID) {
			return nil, errors.New("that share is not running")
		}
		return map[string]any{"log": []string{"Stopped sharing"}}, nil
	case "share.extend":
		mins := a.Minutes
		if mins == 0 {
			mins = 30
		}
		sh, err := e.Shares.Extend(a.ID, time.Duration(mins)*time.Minute)
		if err != nil {
			return nil, err
		}
		return map[string]any{"log": []string{"Shared until " + sh.Expires.Format("15:04")}, "share": sh}, nil
	case "notices.list":
		return e.Notices(), nil
	case "notices.read":
		e.ReadNotices(a.ID)
		return map[string]any{"log": []string{"Marked as read"}}, nil
	case "notices.clear":
		e.ClearNotices()
		return map[string]any{"log": []string{"Cleared"}}, nil
	case "notices.quiet":
		return e.Notices(), e.QuietFor(a.Minutes)
	case "notices.off":
		return e.Notices(), e.SetNoticesOff(a.Kinds)
	case "share.install":
		logf, err := e.InstallShareProvider(a.Provider)
		return map[string]any{"log": []string{"Installing… progress: " + logf}}, err
	case "setup.status":
		return e.Setup(), nil
	case "setup.run":
		return e.RunSetup(a.IDs)
	case "setup.stop":
		return e.StopSetup()
	case "setup.homebrew":
		msg, err := e.InstallHomebrew()
		return map[string]any{"log": []string{msg}}, err
	case "addons.list":
		return e.Addons(), nil
	case "addons.update":
		var p engine.AddonPatch
		_ = json.Unmarshal(body, &p)
		if err := e.SetAddon(a.ID, p); err != nil {
			return nil, err
		}
		return map[string]any{"log": e.Apply(), "addons": e.Addons()}, nil
	case "addons.install":
		logf, err := e.InstallAddon(a.ID)
		return map[string]any{"log": []string{"Installing… progress: " + logf}, "addons": e.Addons()}, err
	case "addons.test_mail":
		msg, err := e.AddonTestMail()
		return map[string]any{"log": []string{msg}}, err
	case "addons.flush":
		msg, err := e.AddonFlush(a.ID)
		return map[string]any{"log": []string{msg}}, err
	case "data.preview", "data.save":
		var ch dbclient.Changes
		if err := json.Unmarshal(body, &ch); err != nil {
			return nil, fmt.Errorf("bad JSON: %w", err)
		}
		if method == "data.preview" {
			return e.Data.Preview(a.ID, ch)
		}
		return e.SaveRows(a.ID, ch, a.NoBackup)
	case "git.hosting", "git.pull_requests", "git.status", "git.branches", "git.log", "git.fetch", "git.pull", "git.checkout", "git.branch",
		"git.push", "git.commit", "git.stash", "git.stash_pop", "git.stash_list", "git.discard", "git.diff":
		return e.Git(method, a.Folder, engine.GitParams{Name: a.Name, Lines: a.Lines, Message: a.Message, File: a.File, Files: a.Files, SetUpstream: a.SetUpstream, Stash: a.Stash})
	case "services.restart":
		log, err := e.RestartService(a.Service)
		return map[string]any{"log": log}, err
	case "services.stop":
		log, err := e.StopService(a.Service)
		return map[string]any{"log": log}, err
	case "worktree.list":
		return e.WorktreeList(a.Folder)
	case "worktree.status":
		return e.WorktreeStatus(a.Folder)
	case "worktree.branches":
		return e.WorktreeBranches(a.Folder)
	case "worktree.add":
		o := engine.WorktreeAddOptions{Base: a.Base, NoEnv: a.CopyEnv != nil && !*a.CopyEnv, NoInstall: a.Install != nil && !*a.Install, CreatedBy: who}
		if a.PR != 0 { // often a stranger's code: nothing it wasn't given
			o.PR, o.NoEnv, o.NoInstall = a.PR, a.CopyEnv == nil || !*a.CopyEnv, a.Install == nil || !*a.Install
			o.Enabled = a.SitePatch.Enabled != nil && *a.SitePatch.Enabled
		}
		if a.SitePatch.Database != nil { // "database" is a SitePatch field too
			o.Database = *a.SitePatch.Database
		}
		return e.WorktreeAdd(a.Folder, a.Branch, o)
	case "worktree.remove":
		log, err := e.WorktreeRemove(a.Folder, engine.WorktreeRemoveOptions{Force: a.Force, DeleteBranch: a.DeleteBranch, DeleteDatabase: a.DeleteDatabase})
		return map[string]any{"log": log}, err
	case "worktree.prune":
		log, err := e.WorktreePrune(a.Folder)
		return map[string]any{"log": log}, err
	case "worktree.reset":
		log, err := e.WorktreeReset(a.Folder, a.Field)
		return map[string]any{"log": log}, err
	case "data.query":
		var r dbclient.QueryRequest
		_ = json.Unmarshal(body, &r)
		return e.RunQuery(a.ID, r, a.NoBackup)
	case "version":
		return map[string]any{"version": version.Version, "changelog": version.Changelog()}, nil
	case "terminal.status":
		home, _ := os.UserHomeDir()
		st := terminal.StatusOf(e.P.Bin, home)
		st.CLI = terminal.BundledCLI()
		return st, nil
	case "terminal.setup":
		return terminal.Setup(e.P.Bin, terminal.BundledCLI())
	case "settings.get":
		return e.Settings(), nil
	case "settings.update":
		var p engine.SettingsPatch
		if err := json.Unmarshal(body, &p); err != nil {
			return nil, fmt.Errorf("bad JSON: %w", err)
		}
		log, err := e.UpdateSettings(p)
		if err != nil {
			return nil, err
		}
		return map[string]any{"log": log, "settings": e.Settings()}, nil
	case "domains.valet":
		return e.ValetSwitch(), nil
	case "domains.switch":
		log, err := e.SwitchFrontDoor(a.To)
		return map[string]any{"log": log, "settings": e.Settings()}, err
	case "sites.connect_db":
		log, err := e.ConnectDatabase(a.Folder, a.Name)
		return map[string]any{"log": log, "sites": e.Sites()}, err
	case "env.keys":
		return e.EnvKeys(a.Folder)
	case "env.protect":
		log, err := e.ProtectEnv(a.Folder, a.Names, a.ClearCache)
		return map[string]any{"log": log}, err
	case "env.unprotect":
		log, err := e.UnprotectEnv(a.Folder, a.Names)
		return map[string]any{"log": log}, err
	case "env.replace":
		log, err := e.ReplaceEnvKey(a.Folder, a.Name, a.NewKey)
		return map[string]any{"log": log}, err
	case "sites.restore_env":
		log, err := e.RestoreEnv(a.Folder)
		return map[string]any{"log": log, "sites": e.Sites()}, err
	case "sites.fix_app_url":
		log, err := e.FixAppURL(a.Folder)
		return map[string]any{"log": log, "sites": e.Sites()}, err
	case "sites.context":
		return e.SiteContext(a.Folder)
	case "sites.takeover":
		log, err := e.TakeOver(a.Folder)
		return map[string]any{"log": log, "sites": e.Sites()}, err
	case "sites.update":
		wasOn := false
		for _, s := range e.Sites() {
			if s.Folder == a.Folder {
				wasOn = s.Enabled
			}
		}
		if err := e.UpdateSite(a.Folder, a.SitePatch); err != nil {
			return nil, err
		}
		log := e.Apply()
		if a.SitePatch.Enabled != nil && *a.SitePatch.Enabled && !wasOn {
			e.SiteReady(a.Folder)
		}
		return map[string]any{"log": log, "sites": e.Sites()}, nil
	case "apply":
		return map[string]any{"log": e.Apply()}, nil
	case "stop":
		return map[string]any{"log": e.StopAll()}, nil
	case "restart":
		return map[string]any{"log": append(e.StopAll(), e.Apply()...)}, nil
	case "logs":
		if a.Lines <= 0 || a.Lines > 5000 {
			a.Lines = 300
		}
		text, err := e.Log(a.Kind, a.Folder, a.Lines)
		return map[string]string{"text": text}, err
	case "db.list":
		return e.Databases()
	case "db.create":
		c, err := e.CreateDatabase(a.Name)
		c.Password = ""
		return c, err
	case "db.renew_login":
		return e.RenewAndConnect(a.Name, a.Folder)
	case "db.credentials":
		return e.DatabaseCredentials(a.Name)
	case "db.backup":
		f, err := e.Backup(a.Name)
		return map[string]string{"file": f}, err
	case "db.export":
		return e.ExportDatabase(a.Name, a.File, a.Mode, a.Overwrite)
	case "db.import":
		log, err := e.ImportFile(a.Name, a.File)
		return map[string]any{"log": log}, err
	case "db.backups":
		return e.Backups(a.Name)
	case "db.restore":
		log, err := e.RestoreBackup(a.Name, a.File)
		return map[string]any{"log": log}, err
	case "pg.backups":
		return e.PGBackups(a.Name)
	case "pg.backup":
		f, err := e.PGBackup(a.Name)
		return map[string]string{"file": f}, err
	case "pg.restore":
		log, err := e.PGRestore(a.Name, a.File)
		return map[string]any{"log": log}, err
	case "db.duplicate":
		log, err := e.DuplicateDatabase(a.Name, a.NewName)
		return map[string]any{"log": log}, err
	case "db.empty":
		log, err := e.EmptyDatabase(a.Name)
		return map[string]any{"log": log}, err
	case "db.drop":
		log, err := e.DropDatabase(a.Name)
		return map[string]any{"log": log}, err
	case "pg.list":
		return e.PGDatabases()
	case "pg.create":
		log, err := e.PGCreate(a.Name)
		return map[string]any{"log": log}, err
	case "pg.export":
		return e.PGExport(a.Name, a.File, a.Mode, a.Overwrite)
	case "pg.import":
		log, err := e.PGImport(a.Name, a.File)
		return map[string]any{"log": log}, err
	case "pg.duplicate":
		log, err := e.PGDuplicate(a.Name, a.NewName)
		return map[string]any{"log": log}, err
	case "pg.empty":
		log, err := e.PGEmpty(a.Name)
		return map[string]any{"log": log}, err
	case "pg.drop":
		log, err := e.PGDrop(a.Name)
		return map[string]any{"log": log}, err
	case "data.export":
		return e.ExportConnection(a.ID, a.Schema, a.File, a.Mode, a.Overwrite)
	case "data.import":
		log, err := e.ImportConnection(a.ID, a.Schema, a.File)
		return map[string]any{"log": log}, err
	case "import.sources":
		return importers.Sources(), nil
	case "import.databases":
		src, ok := importers.FindSource(a.Source)
		if !ok {
			return nil, errors.New("unknown source")
		}
		db, err := src.Connect(a.User, a.Password)
		if err != nil {
			return nil, err
		}
		defer db.Close()
		return listSourceDBs(db)
	case "import.database":
		return e.ImportDatabase(a.Source, a.User, a.Password, a.Name)
	case "tools.adminer":
		on := a.Enabled != nil && *a.Enabled
		log, err := e.SetAdminer(on)
		return map[string]any{"log": log, "adminer": e.Adminer()}, err
	case "mysql.root_password":
		pw, err := e.SetRootPassword(a.Password)
		return map[string]any{"password": pw, "log": []string{"Root password changed and saved in the keychain"}}, err
	case "version.check":
		return version.Check(), nil
	case "update.status":
		return e.UpdateState(), nil
	case "update.check":
		return e.CheckUpdate(), nil
	case "update.download":
		return e.DownloadUpdate()
	case "update.install", "update.rollback":
		if err := e.InstallUpdate(a.AppPath, a.AppPID, a.Then, method == "update.rollback"); err != nil {
			return nil, err
		}
		if s.Quit != nil { // the helper waits for this service to stop before swapping the app
			go func() { time.Sleep(300 * time.Millisecond); close(s.Quit) }()
		}
		return map[string]string{"status": "installing"}, nil
	case "problems.list":
		return e.Problems(a.Dismissed), nil
	case "problems.preview":
		return e.PreviewProblem(a.ID, a.Bundle, false)
	case "problems.send":
		id, err := e.SendProblem(a.ID, a.Bundle)
		return map[string]any{"event_id": id, "log": []string{"Report sent. Thank you!"}}, err
	case "problems.dismiss":
		e.DismissProblem(a.ID)
		return map[string]bool{"ok": true}, nil
	case "problems.restore":
		e.RestoreProblem(a.ID)
		return map[string]bool{"ok": true}, nil
	case "problems.ui":
		msg := strings.TrimSpace(a.Message)
		title := strings.TrimPrefix(strings.TrimPrefix(msg, "[ui] error: "), "[ui] promise: ")
		e.AddProblem(problems.KindUI, "App error: "+title, msg)
		return map[string]bool{"ok": true}, nil
	case "storage.list":
		return e.Storage(), nil
	case "storage.clean":
		msg, err := e.CleanStorage(a.ID)
		return map[string]any{"log": []string{msg}}, err
	case "php.info":
		var out []lsruntime.PHPInfo
		for _, v := range lsruntime.PHPVersions() {
			out = append(out, lsruntime.Info(v))
		}
		return out, nil
	case "agents.list":
		return agentcfg.List(mcpCommand()), nil
	case "agents.connect":
		added, err := agentcfg.Connect(a.ID, mcpCommand())
		return map[string]any{"added": added, "log": []string{"Connected. Restart the agent app to pick it up."}}, err
	case "agents.disconnect":
		return map[string]any{"log": []string{"Disconnected"}}, agentcfg.Disconnect(a.ID)
	case "sites.hide":
		log, err := e.HideSite(a.Folder)
		return map[string]any{"log": log}, err
	case "sites.unhide":
		log, err := e.UnhideSite(a.Folder)
		return map[string]any{"log": log}, err
	case "sites.hidden":
		return e.HiddenSites(), nil
	case "sites.rename":
		log, err := e.RenameSite(a.Folder, a.NewName)
		return map[string]any{"log": log}, err
	case "sites.trash":
		log, err := e.TrashSite(a.Folder, a.Name)
		return map[string]any{"log": log}, err
	case "apps.list":
		return e.InstalledApps(), nil
	case "apps.default":
		return map[string]any{"log": []string{"Saved"}}, e.SetDefaultApp(a.Kind, a.App)
	case "db.open_in":
		return map[string]any{"log": []string{"Opened " + a.Name}}, openDatabaseIn(e, a.Name, a.App)
	case "open":
		return nil, openProject(e, a.Folder, a.App, a.Remember, a.File, a.Line)
	}
	return nil, fmt.Errorf("unknown method %q (see methods)", method)
}

// fileInside is a regular file of the project. Log lines name these files, so a path or a link that leads outside is refused.
func fileInside(dir, file string) (string, error) {
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	p, err := filepath.EvalSymlinks(filepath.Join(root, file))
	if err != nil {
		return "", errors.New("this project has no file " + file)
	}
	rel, err := filepath.Rel(root, p)
	if err != nil || !filepath.IsLocal(rel) {
		return "", errors.New("that file is outside the project")
	}
	if st, err := os.Stat(p); err != nil || !st.Mode().IsRegular() {
		return "", errors.New("that is not a file")
	}
	return p, nil
}

func openProject(e *engine.Engine, folder, app string, remember bool, file string, line int) error {
	var site *engine.SiteView
	for _, s := range e.Sites() {
		if s.Folder == folder {
			cp := s
			site = &cp
		}
	}
	if site == nil {
		return errors.New("unknown project")
	}
	if app == "browser" {
		if site.URL == "" { // switched off, and not served by Valet either
			return errors.New("project is switched off")
		}
		engine.WaitServed(site.URL, 15*time.Second)
		return openURL(site.URL)
	}
	if app == "" {
		app = "editor"
	}
	id, err := e.ResolveApp(app)
	if err != nil {
		return err
	}
	a, err := apps.Find(id)
	if err != nil {
		return err
	}
	switch a.Kind {
	case "browser":
		if site.URL == "" {
			return errors.New("project is switched off")
		}
		engine.WaitServed(site.URL, 15*time.Second)
		return apps.Open(a, site.URL)
	case "database":
		return errors.New("open a database from Databases instead")
	}
	target := site.Path
	if file != "" {
		if a.Kind != "editor" {
			return errors.New("a file can only be opened in a code editor")
		}
		if file == ".env" { // may be a link to a file kept elsewhere
			target = filepath.Join(site.Path, ".env")
			if _, err := os.Stat(target); err != nil {
				return errors.New("this project has no .env file")
			}
		} else if target, err = fileInside(site.Path, file); err != nil {
			return err
		}
	}
	if err := apps.OpenAt(a, target, line); err != nil {
		return err
	}
	if remember {
		if !apps.IsDefaultKind(a.Kind) {
			return errors.New("only a code editor or a terminal can be the default")
		}
		return e.SetDefaultApp(a.Kind, a.ID)
	}
	return nil
}

// openDatabaseIn opens a LocalSites database in a database app, without the password (it never goes on a command line).
func openDatabaseIn(e *engine.Engine, name, app string) error {
	a, err := apps.Find(app)
	if err != nil {
		return err
	}
	if a.Kind != "database" {
		return errors.New("not a database app")
	}
	c, err := e.DatabaseCredentials(name)
	if err != nil {
		return err
	}
	u := url.URL{Scheme: "mysql", User: url.User(c.User), Host: fmt.Sprintf("127.0.0.1:%d", c.Port), Path: "/" + c.Database}
	return apps.Open(a, u.String())
}

func openURL(u string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("/usr/bin/open", u).Run()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", u).Run()
	default:
		return exec.Command("xdg-open", u).Run()
	}
}

/* ----------------------------------------------------------------- client */

// Client talks to a running LocalSites daemon.
type Client struct {
	hc    *http.Client
	token string // the file: a restarted service has a new token, and an AI app's connection outlives restarts
	name  string // shown in the activity feed: app, cli, mcp, devui
	sock  string
	agent string // the agent app's own name, from its MCP hello (shown on approval requests)
}

// WithAgent returns a copy of the client that also names the agent app it serves.
func (c *Client) WithAgent(name string) *Client {
	cp := *c
	cp.agent = name
	return &cp
}

// As returns a copy of the client that identifies itself as name in the activity feed.
func (c *Client) As(name string) *Client {
	cp := *c
	cp.name = name
	return &cp
}

// Dial connects to the daemon. Returns an error if it is not running.
func Dial(p paths.Paths) (*Client, error) {
	sock := socketPath(p)
	c := &Client{token: tokenPath(p), sock: sock, hc: &http.Client{
		Timeout: 10 * time.Minute, // imports and first MySQL start can take a while
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sock)
		}},
	}}
	// a cheap call: "status" collects every service and takes ~60 ms, which every command and every `php` in a terminal paid
	if _, err := c.Call("methods", nil); err != nil {
		return nil, err
	}
	return c, nil
}

// Call invokes method with params (any JSON-able value) and returns the raw JSON result.
//
// A restarting service can drop the request half-way. One that only reads is sent once more; one that
// changes something may already have run, so the caller decides.
func (c *Client) Call(method string, params any) (json.RawMessage, error) {
	if slices.Contains(carrySecrets, method) && serviceProvable() {
		c = c.proven()
	}
	b, err := c.send(method, params)
	if !dropped(err) {
		return b, err
	}
	c.hc.CloseIdleConnections()
	if slices.Contains(repeatable, method) {
		return c.send(method, params)
	}
	return nil, &notResponding{fmt.Errorf("LocalSites stopped or restarted during this request, so it may or may not have gone through. Check before you try again: %w", err)}
}

// dropped: the connection broke after it was made. A service that isn't there, or a slow one, is not that.
func dropped(err error) bool {
	var ue *url.Error
	if !errors.As(err, &ue) || ue.Timeout() {
		return false
	}
	var op *net.OpError
	return !errors.As(err, &op) || op.Op != "dial"
}

// carrySecrets are the requests that hand the service a password or a key.
var carrySecrets = []string{"secrets.unlock", "env.replace", "data.connection.save", "data.password", "data.test",
	"mysql.root_password", "import.databases", "import.database", "share.start"}

// The signed Mac app checks who is listening before it sends one of those: any program running as the same
// person could have put its own socket in the service's place. Variables so a test can stand in.
var (
	serviceProvable = func() bool { return runtime.GOOS == "darwin" && canProveApp() }
	serviceIsSelf   = peerIsSelf
)

// proven returns a copy of the client for one request, over a new connection that is closed before anything
// is sent when the program at the other end isn't signed like this one.
func (c *Client) proven() *Client {
	cp := *c
	cp.hc = &http.Client{Timeout: c.hc.Timeout, Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		conn, err := d.DialContext(ctx, "unix", c.sock)
		if err == nil && !serviceIsSelf(conn) {
			conn.Close()
			return nil, &net.OpError{Op: "dial", Net: "unix", Err: errors.New("another program answers in place of LocalSites, so nothing was sent")} // "dial": see dropped
		}
		return conn, err
	}}}
	return &cp
}

// repeatable are the reads worth sending again. A list, not "!Mutates": answering a permission card or
// unlocking the passwords isn't marked as a change, yet must not run twice.
var repeatable = []string{"methods", "version", "status", "settings.get", "sites.list", "sites.context", "sites.which_php", "sites.check",
	"doctor", "attention", "logs", "activity", "php.info", "db.list", "data.connections", "data.schemas", "data.tables", "data.structure",
	"data.rows", "git.status", "git.log", "worktree.list", "worktree.status", "events.wait"}

func (c *Client) send(method string, params any) (json.RawMessage, error) {
	tok, err := os.ReadFile(c.token)
	if err != nil {
		return nil, &notResponding{errors.New("LocalSites is not running")}
	}
	var body io.Reader = strings.NewReader("{}")
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return nil, err
		}
		body = strings.NewReader(string(b))
	}
	req, _ := http.NewRequest(http.MethodPost, "http://localsites/v1/"+method, body)
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(tok)))
	if c.name != "" {
		req.Header.Set("X-LocalSites-Client", c.name)
	}
	if c.agent != "" {
		req.Header.Set("X-LocalSites-Agent", c.agent)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.hc.Do(req)
	if err != nil {
		return nil, &notResponding{fmt.Errorf("LocalSites is not responding, try again in a moment: %w", err)}
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK {
		var e struct {
			Error  string             `json:"error"`
			Fields engine.FieldErrors `json:"fields"`
		}
		_ = json.Unmarshal(b, &e)
		if len(e.Fields) > 0 {
			return nil, e.Fields
		}
		return nil, errors.New(e.Error)
	}
	return b, nil
}

// notResponding: nothing answered (no service, or it's starting); any other error is the service's answer.
type notResponding struct{ err error }

func (e *notResponding) Error() string { return e.err.Error() }
func (e *notResponding) Unwrap() error { return e.err }

// Answered reports whether err is the service's own answer (a refusal, say), not a sign that it isn't
// running: starting another service would not help then.
func Answered(err error) bool {
	var n *notResponding
	return err != nil && !errors.As(err, &n)
}

func creator(client, agent string) string {
	if a := agentName(agent); a != "" {
		return a
	}
	return client
}

func isDestructive(method string) bool {
	for _, m := range Methods {
		if m.Name == method {
			return m.Destructive || m.Approve
		}
	}
	return false
}

// TrustedClient: the person using LocalSites directly (the app, the dev UI, the CLI typed in a
// terminal). Agents (mcp), scripts and unnamed callers are not.
func TrustedClient(client string) bool {
	return client == "app" || client == "devui" || client == "cli"
}

// approvalFields: fields of an ordinary call that need the person's approval when an agent sends them
// (a start command or environment runs code; these settings change what is served or sent).
var approvalFields = map[string]func(k string) bool{
	"sites.update": func(k string) bool { return k == "command" || k == "kind" || k == "env_vars" },
	"worktree.add": func(k string) bool { return k == "pr" },
	"settings.update": func(k string) bool {
		return k == "sites_root" || k == "roots" || k == "start_at_login" || k == "report_mode" || strings.HasPrefix(k, "update_")
	},
}

// ApprovalFields lists, for the MCP tool descriptions, which fields of method need approval.
func ApprovalFields(method string, names []string) []string {
	f, ok := approvalFields[method]
	if !ok {
		return nil
	}
	var out []string
	for _, n := range names {
		if f(n) {
			out = append(out, n)
		}
	}
	return out
}

// NeedsApproval reports whether a call waits for the person to approve it in the app.
func NeedsApproval(client, method string, body []byte) bool {
	return needsApproval(TrustedClient(client), method, body)
}

// terminalAnswer: the proven command-line program asking who waits, or answering for the person at the keyboard.
func terminalAnswer(client string, proven bool, method string) bool {
	return terminalAnswers && client == "cli" && proven && (method == "connections.waiting" || method == "connections.answer")
}

type peerKey struct{}
type callerKey struct{}

// callerTrust decides how far a caller is trusted.
//
// When this service can check signatures (a signed release on macOS), only LocalSites itself, signed like
// the service, is the app. A command typed in a terminal is no longer taken at its word (a program can give
// itself a pretend terminal), but its person-only requests wait for Approve in the app instead of being
// refused: askable. Without signatures (Linux, development builds) the caller's own name decides, as before.
//
// On Windows (provenCLIOnly) there is no app and no signature: only the CLI, proven by its program file, is trusted.
func callerTrust(client string, proven, canProve bool) (trusted, askable bool) {
	return callerTrustFor(client, proven, canProve, provenCLIOnly)
}

func callerTrustFor(client string, proven, canProve, cliOnly bool) (trusted, askable bool) {
	if cliOnly {
		return client == "cli" && proven, false
	}
	if !canProve {
		return TrustedClient(client), false
	}
	if client == "app" && proven {
		return true, false
	}
	return false, client == "cli"
}

// personOnly: requests agents and scripts can't make at all; a terminal command asks for them instead.
func personOnly(method string) bool {
	switch method {
	case "update.install", "update.rollback", "sites.trash", "projects.wp_admin_password", "setup.homebrew", "setup.stop", "problems.send", "problems.ui":
		return true
	}
	return false
}

// changesPullRequest: agents and scripts also ask before any change to a pull request's worktree (switching it
// on runs a stranger's code), and before putting its code into another one.
func (s *Server) changesPullRequest(method string, body []byte) bool {
	if m, ok := FindMethod(method); !ok || !m.Mutates {
		return false
	}
	var a struct{ Folder, Branch, Base, Name string }
	_ = json.Unmarshal(body, &a)
	if method != "git.checkout" {
		a.Name = "" // a branch only there
	}
	return a.Folder != "" && s.E.PullRequestCode(a.Folder, a.Branch, a.Base, a.Name)
}

func withoutBackup(body []byte) bool {
	var a struct {
		NoBackup bool `json:"no_backup"`
	}
	_ = json.Unmarshal(body, &a)
	return a.NoBackup
}

var fieldName = regexp.MustCompile(`^[a-z0-9_]+$`)

// plainFields: every field is named the way the checks below (and the approval prompt) look for it. Go also
// reads "Command" into command, so any other spelling would slip past them.
func plainFields(body []byte) bool {
	var m map[string]json.RawMessage
	_ = json.Unmarshal(body, &m) // what isn't an object is refused when the call reads it
	for k := range m {
		if !fieldName.MatchString(k) {
			return false
		}
	}
	return true
}

func needsApproval(trusted bool, method string, body []byte) bool {
	if trusted {
		return false
	}
	if isDestructive(method) {
		return true
	}
	if method == "tools.adminer" { // switching it on opens every database to a web page
		var m struct {
			Enabled bool `json:"enabled"`
		}
		_ = json.Unmarshal(body, &m)
		return m.Enabled
	}
	if f, ok := approvalFields[method]; ok {
		var m map[string]json.RawMessage
		_ = json.Unmarshal(body, &m)
		for k := range m {
			if f(k) {
				return true
			}
		}
	}
	return false
}

// mcpCommand is the program agents start for MCP: this service's own executable (the app or the CLI).
func mcpCommand() string {
	p, _ := os.Executable()
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	return p
}
