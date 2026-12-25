# Security model

LocalSites runs development servers on your own computer. The goal is that nothing it starts is reachable from
the network, and that its credentials and certificates can't be misused outside your machine.

- **Loopback only.** Apache (`127.0.0.1:8744`), MySQL (`127.0.0.1:3307`, X Protocol off), the front door and the
  DNS server bind to 127.0.0.1. Nothing listens on your LAN.
- **Control API.** A unix socket in an owner-only directory (`0600`) plus a random bearer token rotated on every
  start. Request bodies are size-limited.
- **Certificates.** The LocalSites root CA carries X.509 name constraints: it can only sign `*.test`, `localhost`
  and loopback IPs. A certificate for any real domain fails verification even if the CA key leaked
  (see `internal/ca/ca_test.go`). Leaf certificates last 397 days.
- **Secrets.** The MySQL root password and per-project passwords are generated randomly and stored in the macOS
  Keychain (Credential Manager on Windows, encrypted for your Windows user so a copied disk or another account can't
  read them; the desktop keyring, or an owner-only file, on Linux). On the Mac they're kept in an encrypted file whose
  key only LocalSites itself can read from the keychain; on Windows and Linux, other programs running as you can read
  them. If the MySQL root password is lost, Settings → MySQL → Root password sets a new one by restarting MySQL once
  with an owner-only file. If a project's own login is lost, Databases → Renew login (or
  `localsites db renew-login <name>`) gives it a new password after you approve it. They're passed to tools through
  stdin or an inherited pipe, never as command-line arguments or environment
  variables. The PostgreSQL add-on needs a password over TCP (also in the Keychain); LocalSites itself uses
  its socket, in a folder only you can open. MinIO gets a random password per Mac.
  The first-start password file is `0600` and deleted once MySQL is up.
  Where each password lives and how to get it back: [docs/PASSWORDS.md](docs/PASSWORDS.md).
- **Least privilege in MySQL.** Each project gets its own user with rights to its own database only.
  `LOAD DATA LOCAL` is disabled.
- **Isolation between projects.** One PHP-FPM pool per project with its own temp dir and logs; `clear_env` on.
  Apache denies `.ht*`, `.env` and `.git` files by default.
- **Copying from MAMP is read-only.** Source databases are dumped with `--single-transaction`; nothing is written
  to the source. The dump is kept as a backup.
- **Importing a .sql file can't run anything.** MySQL files load with the database's own login (it can't touch
  other databases or create logins). PostgreSQL files load with psql's own commands off (`\restrict`) and
  without superuser rights. SQLite files load in sqlite3's safe mode. A backup is made first.
- **Sharing a site.** Visitors need a password by default (bore always needs one). The site sees the visitor's
  address, never 127.0.0.1, so "localhost only" pages stay closed. Hidden files (`.env`, `.git`) are never served.
- **What a release is made of.** Each release has a parts list for each platform (`.sbom.json`, CycloneDX), read from
  the released programs. GitHub checks the code against Go's list of reported security holes on every change and
  once a week, and refuses pushes that contain known kinds of keys.
- **Agents.** API methods are labelled `mutates`, `destructive`, `approve` and `sensitive`. See below.

Report security issues privately to the maintainers rather than in public issues.

## AI agents

Risky requests from AI agents (MCP), scripts and other non-interactive callers wait in the app until the person
approves them: anything that stops sites or loses work, exports or imports data, edits a project's `.env`,
sets a start command or environment variables, or changes where projects live, what starts at login, or
how problem reports and updates behave. This protects against an agent acting on its own, for example after
reading a prompt injection in a project file.

## Programs that connect

Every connection is checked at a gate. LocalSites asks the system which process is on the other end of the socket
and names the caller by the program that started it, walking past shells and LocalSites' own command line. On
macOS a signed program is named by its developer team and app ID, checked against its code signature; anything
else is named by its path. A program seen for the first time gets one Allow or Deny card in the app, and the
answer is kept in an owner-only file. Settings → Connections lists every program, whether it was verified, and
when it last connected, with Allow, Deny, Passwords, Forget and Reset. Methods that reveal passwords need that
program's Passwords switch, or an approval each time. A program set to "Can only look" is refused everything
that changes something, and can't ask for it. A caller whose program can't be found is asked every time.

On Windows there is no app yet, and on Linux the app may not be open (a terminal, an ssh session or a CI runner has
no app). There the question is asked in the terminal: a program seen for the first time is turned away at once and
remembered for ten minutes, and the person runs `localsites connections allow` once to answer it. On Linux the app is
asked instead only while it has called in the last minute. Only LocalSites' own command-line program can answer (it is
told apart by its program file, not by what it says), it reads the answer from the terminal itself, never from a pipe,
and the person must type the program's name to allow it. Each answer is written to the activity log as "answered in a
terminal (not verified)". A program that can't be told apart is refused. A terminal answer proves a terminal exists,
not that a person typed it. The gate stops agents that follow the rules and makes evasion deliberate and visible. It is
not a defence against malware running as you, which could run that command too. Allowing in the Mac app is
signature-proven and stronger. Allowing a terminal app (Terminal, iTerm and the like) lets in every command that runs in it,
including one another program makes the terminal run. On the Mac, macOS asks you first whenever a program wants to control
a terminal app ("… wants to control Terminal"): say no unless you started that program for this.

In the signed Mac app the list of allowed programs is signed with a key only LocalSites can read. If another program
edits, replaces or deletes the list, LocalSites empties it, every program asks again, and Settings → Connections and
the activity log say so. Until the app has opened once after a restart the list can't be checked, so no program gets
in. Limits: putting back an older copy of the list together with its signature is not noticed, and on Linux and
Windows there is no such key, so a program running as you can edit the list there.

Limits: a program you have allowed can be misused by whatever runs inside it, and an unsigned program can be
replaced on disk by another under the same path. On Linux and Windows LocalSites' own programs are known by their
file, so a program running as you can start one of them, run its own code inside it (as a debugger does) and be taken
for LocalSites. The signed Mac app doesn't allow that. The gate doesn't stop a program running
as you from reading your files, including the service token, so it raises the bar rather than isolating you from
your own account.

On Linux the running service's memory, which holds passwords and keys in use, can't be read by your other programs
or end up in a crash dump. On the Mac the service trusts the system's certificates only, whatever certificate list
the program that started it names, and never keeps passwords in a plain file outside a test sandbox.

Logs that agents read through MCP, the CLI or the API have known secret values cut out and replaced with `[secret NAME]`: the environment variables saved in LocalSites, and values of secret-looking names (password, secret, token, key) in each project's `.env` and `.env.local`. Limits: values shorter than 8 characters stay, passwords in the keychain are not yet included, and an agent that reads the log file on disk directly is not stopped.

## Protected keys

A PHP project's keys can leave its `.env` (project → Settings → Keys, Mac and Linux). LocalSites keeps the original lines in its encrypted store and hands the values to that project's PHP through a private pipe when PHP starts. They are not in `.env`, a settings file, the process list or another project. Everything the site sends out passes through LocalSites first, which replaces each protected value with the same number of `*`: in pages, headers, `phpinfo()`, error pages and the web server's error log, also as JSON, HTML, an address or base64. An agent can list the names and ask to protect one (you approve it); it can't put one back, replace one or read a value through LocalSites, and neither can a command in a terminal. Code from a pull request gets no keys.

Limits: the project's own code has to be able to use its keys, so code written on purpose to leak one still can, for example by reversing it, writing it to a file or sending it somewhere. Values shorter than 8 characters and ordinary words (only lowercase letters, fewer than 16) aren't masked, because that would break pages; nor are pages the site compresses itself, and PHP's own error log file on disk can hold a key that the code logs. Programs the site starts inherit them. A program running as you, or code from a pull request, could also ask that project's PHP to run a file of its own, or replace the PHP that Homebrew installed, and read the keys there. `php artisan` and other commands don't get them. On Linux, another program running as you can read the store. Versions before 1.11.0 don't know protected keys: put them back in `.env` before you install an older one (switching back in the app asks for that first). A key that was in a chat, a commit or a copy of `.env` before is not made safe by this: make a new one at the service it belongs to, then use Replace.
