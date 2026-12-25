# Architecture

```
 Browser ──https://shop.test──▶ Front door ──TLS, 127.0.0.1:8744──▶ Apache ──unix socket──▶ PHP-FPM pool "shop" (PHP 8.3)
                                (Valet nginx or built-in proxy)          │                         │
                                                                     .htaccess              MySQL 8.4 (127.0.0.1:3307 + socket)
 Desktop app ─┐                                                                                  or MAMP's MySQL during migration
 CLI ─────────┼──HTTP over unix socket + token──▶ localsites daemon (engine + supervisor)
 AI agents ───┘
```

## Pieces

| Package | Job |
|---|---|
| `internal/engine` | Turns config into running services: discovers projects, validates changes, writes configs, starts/reloads processes |
| `internal/proc` | Supervises Apache, PHP-FPM and MySQL as child processes; restarts on crash with backoff |
| `internal/services` | Renders `httpd.conf`, `php-fpm.conf` (one pool per project), `my.cnf`; MySQL admin, backup, restore |
| `internal/frontdoor` | `valet` driver (reuse Laravel Valet's nginx + DNS) or `builtin` (Go HTTPS proxy + `.test` DNS server) |
| `internal/ca` | Certificate authority **name-constrained** to `.test`, `localhost` and loopback IPs |
| `internal/secrets` | On a signed Mac build: one encrypted file (`passwords.enc`, AES-256-GCM) whose key is a native keychain item `vault-key-<n>` only the build that made it can read; the app hands the key to the service, and an update hands it to the new build (D13, D14, D16). Unsigned builds use the macOS Keychain through `/usr/bin/security` (values on stdin, never in `ps`). Linux: the Secret Service; Windows: Credential Manager; an owner-only file when neither is there. Only `ErrNotFound` means missing: use `secrets.GetOrCreate`, never generate a password after any other error |
| `internal/importers` | Read MAMP PRO / MAMP / XAMPP hosts; copy databases read-only and verify row by row |
| `internal/api` | Local API (one method list shared by the app, the CLI and agents) |
| `internal/runtime` | Finds PHP, Apache, MySQL (Homebrew; on Windows what `internal/programs` installed) |
| `internal/programs` | Windows only: downloads Apache, PHP and MySQL from their makers, checks size and SHA-256, unpacks |
| `desktop/` | Wails app: native window using the OS web view; plain HTML/CSS/JS UI, no build step |

### Connections

Every program that is not the app passes a gate before anything else. The service asks the operating system who is on the
other end of the socket (the peer's process id), walks up past LocalSites itself and shells to the first other program, and
names it: on macOS by its code signature (`mac:<team>:<identifier>`, the outermost `.app` for helper processes), otherwise
by its file path. A program seen for the first time waits for Allow or Deny in the app (`connections.allow`, one card however
many calls arrive, 90 seconds, never "for a while"); the answer is kept in `connectors.json` in the data folder
(`connectors.list`, `connectors.update`, `connectors.remove`, the app only). In cert-signed Mac builds `connectors.sig` holds
its HMAC, made with a key derived from the vault key (`secrets.Signer`): a list that doesn't match is emptied, recorded, and
reported by `connectors.changed`; while the vault is locked the gate waits 10 seconds, then refuses. Passwords and other secrets (methods marked
`Sensitive`) go only to a program the person gave the Secrets permission; otherwise each call asks.

Where `terminalAnswers` is set (Windows, Linux) a new program can be answered in a terminal. On Windows there is no app to
ask in (`askInApp` is false): a new program is refused at once. On Linux the gate asks in the app only if `appPresent()`
(a proven app call in the last 60 seconds); otherwise it refuses at once too, so a terminal, ssh or CI run never waits 90
seconds. Either way the program is put on a waiting list in memory (20 entries, 10 minutes; `connections.waiting`), and the
person answers in a terminal with `localsites connections allow` (`connections.answer`, the name and path come from the
waiting entry; the person types the program's name to allow it, the CLI reads `CONIN$` or `/dev/tty`, never a pipe). Only
the CLI, proven by `peerIsSelf` (the peer's program file is LocalSites' own), may call those two requests; "app" and
"devui" may not, and neither request is offered to MCP. Each answer goes to the activity log as "answered in a terminal
(not verified)": a terminal proves a terminal exists, not that a person typed. The gate stops agents that follow the rules
and makes evasion deliberate and visible; it is no defence against malware running as the person. Approval in the Mac app
is signature-proven and stronger.
`localsites connections` lists the saved answers and `localsites connections remove <name or id>` forgets one.

Limits: it stops programs LocalSites hasn't seen and scripts started by them (a script run by an allowed app is a program of
its own, so it asks). It can't stop harmful software running as the person inside an allowed app. Linux knows programs by
path only, so nothing is "verified" there. Windows has no gate yet.

## Git worktrees

Every worktree of a project is its own site at `<branch>.<project address>` (id `<project>@<folder>`). It
inherits the project's settings; its saved entry in `config.json` holds only `worktree_created_by`,
`worktree_db_copy` and `database` until someone changes a setting on it (`worktree.reset` goes back).
`Sites()` reads `.git/worktrees` and never starts git; `worktree.status` does.

- `worktree.status {folder}` returns a list of `{id, branch, path, domain, url, enabled, ahead, behind, base, dirty, dirty_files, unpushed, merged, last_commit, created_by, missing, error}`.
- `worktree.branches {folder}` returns `{current, branches: [{name, ref, remote, current, has_local, worktree, subject, when}]}`.
- `worktree.add {folder, branch, base, copy_env, install, database}` returns `{log, folder, url, steps: [{step, ok, detail}]}`.
- `worktree.add {folder, pr, enabled, copy_env, install, database}` does the same for a GitHub pull request, fetched with
  git into the branch `pr-<number>`. It is often a stranger's code, so its entry is saved as switched off before the folder
  exists, everything not asked for with `true` is left out, and agents and scripts need approval.
- `worktree.remove {folder, force, delete_branch, delete_database}`, `worktree.prune {folder}`, `worktree.reset {folder}` return `{log}`.

## API method groups added in 1.8.0

Every one is in the method list (`localsites methods --json`), so the app, the CLI and agents share it.

- `worktree.*`: see above.
- `git.*` writes: `git.commit`, `git.push`, `git.stash`, `git.stash_pop`, `git.stash_list`, `git.discard`, `git.diff`; `git.pull` takes `stash` and returns `needs_stash` when it needs one. `git.fetch` never changes files. The daemon fetches every switched-on project's remote every 10 minutes (`AutoFetchLoop`, off in Settings → General) and never pulls.
- `projects.*`: `projects.probe_git`, `projects.new`, `projects.new_status`, `projects.new_retry` (a background job with steps; a failed step can be retried) and `projects.wp_admin_password`.
- `services.restart {service}`: restarts one service and leaves the others running.
- `services.stop {service}`: stops one service and leaves the others running. Nothing is saved: the next apply, or a project that needs MySQL, starts it again.
- `sites.ready {folder, timeout_ms}`: waits until the project's address answers. `sites.fix_app_url {folder}`: sets `APP_URL` to `https://<domain>`; the old `.env` is backed up and `sites.restore_env` undoes it.
- `domains.valet`: whether the .test addresses can move between Laravel Valet and the built-in front door, and what that changes. `domains.switch {to}` moves them (the app only). One root script makes the change, waits for the service to check the projects, and undoes it without a "yes" (`internal/engine/valetswitch.go`).
- `env.keys {folder}`: names in a project's `.env` and which are protected, never values. `env.protect {folder, names, clear_cache}` (agents need approval), `env.unprotect` and `env.replace` (the app only). The values go to PHP-FPM through file 3, see `services.FPMSecrets`; changing one restarts that PHP version instead of reloading it. For such a site the web server's PHP socket belongs to `engine/keymask.go`, which passes FastCGI on to PHP's own socket (`fpk-…`) and masks the values in the answers.
- `terminal.status`, `terminal.setup`: write `php` and `composer` shims that follow each project's PHP version, and a `localsites` link, into LocalSites' bin folder (`internal/terminal`). Startup files are never edited.

The Mac app is also the CLI: `LocalSites.app/Contents/Resources/bin/localsites` is a relative symlink to the app binary, which runs the command line tool (`internal/cli`) when started under that name, before any window code is set up. One engine, no second binary; `localsites shell-setup` (and Settings → Advanced → Terminal) prints the one `export PATH` line to add. `localsites use`, `which-php` and `shell-setup` work without the service running.

### Approvals

A method marked `Destructive` waits in the app for Approve or Deny when an agent or script calls it. A method marked `Approve` is not destructive but runs code or moves data, so agents confirm it too: `git.commit`, `git.push`, `projects.new`, `projects.new_retry`, `sites.fix_app_url`. `git.discard`, `services.restart`, `services.stop`, `worktree.remove` and `worktree.prune` are `Destructive`. Only the person can read a WordPress admin password.

## Decisions

- Go: one static binary per OS, easy process management, no runtime to install.
- Wails instead of Electron: it uses the system web view (WebKit/WebView2/WebKitGTK), so the app is about 19 MB instead of 150 MB or more.
- Apache behind a front door: `.htaccess` keeps working for classic PHP apps, and the front door gives clean
  `name.test` URLs and real certificates. On Macs with Valet, both tools share ports 80 and 443.
- One PHP-FPM pool per project: separate logs, temp dirs and settings, so a crash or setting in one project
  doesn't affect another.
- MySQL 8.4 LTS: supported until 2032. `sql_mode` and `lower_case_table_names` match MAMP's 5.7 so imported
  apps behave the same.
- Copy, never move: imports read the source, keep its dump as a backup, verify every table, and only then
  create the project's login. Switching a project to the new server is a separate, reversible choice.

## Roadmap

1. Phase 1 (this one), macOS: engine, CLI, desktop app, Apache/PHP/MySQL 8.4, MAMP PRO importer.
2. Phase 2: Docker mode per project (compose file generated from the same settings), MCP server, Redis & Mailpit add-ons.
3. Phase 3: Windows and Linux runtimes (static PHP builds, packaged Apache/MySQL), built-in front door with OS DNS
   setup, XAMPP/Laragon importers, signed installers and auto-update, public release.
