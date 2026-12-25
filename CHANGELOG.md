# Changelog

Every LocalSites release, newest first. Written from `internal/version/changelog.json` by
`go run ./tools/release changelog`; the app shows the same list under What's new. Versions follow
[semantic versioning](https://semver.org): a new feature raises the middle number, a fix the last one.

## 1.12.0 (2026-12-25): Your own addresses, without Valet

### New

- Mac with Valet: LocalSites can take over the .test addresses with its own web server and certificate, and give them back, with one button in Settings under Domains & ports. If a running project doesn't open afterwards, Valet is put back by itself
- Let an AI app only look: in Settings, Connections, choose "Can only look" and LocalSites refuses everything that changes something, without asking you

### Fixed

- When PHP refuses a project's new settings, the site keeps answering with the old ones instead of showing an error
- Projects on Nginx open at once after a settings change; before, some requests in the first moment got the wrong page
- Mac: while your saved passwords are still locked, projects start at once; before, they could wait 20 seconds or more
- Mac with a VPN or network filter installed: helper programs that LocalSites starts could get stuck and keep the processor busy for hours. LocalSites no longer loads the part of macOS where they got stuck

### Security

- Linux: other programs of the same user can't read the LocalSites service's memory, where protected keys pass through
- Mac and Windows: a program that starts LocalSites can no longer choose which certificates it trusts
- Setting up .test addresses: a program running as you can't swap the files that are installed with your password

## 1.11.0 (2026-12-25): Keys out of AI agents' reach

### New

- Keep a PHP project's keys out of .env: LocalSites stores them encrypted and gives them only to the running site, so an AI agent that opens the file finds nothing, and a page that would show a key shows **** (Mac and Linux, in the project's Settings under Keys)
- See the requests a PHP project answered, with time and status, from the log the web server already keeps; values in addresses are hidden
- Click a PHP error in a project's log to open the file at that line in VS Code, Cursor, Zed, Sublime Text, PhpStorm and others
- Save rows and query results as an SQL file
- Doctor says until when each installed PHP version gets security fixes

### Improved

- Every page starts at the same left edge, lists have no boxes around them, and Overview says each thing once
- Mac with Valet: switching a project on or off no longer restarts nginx each time

### Fixed

- Undoing a change to a project's .env no longer moves the project to MAMP's MySQL when it wasn't using it
- An AI app's request that was cut off by a restart is sent again when it only reads; anything else says that it may or may not have gone through
- Linux: LocalSites' certificate works in Chromium from the Snap store, and a failed .test setup says so
- Linux and Windows: Claude Desktop, VS Code and Claude Code are found where they keep their settings
- Data browser: the # column and row numbers stay in place when a wide table scrolls, only the rows scroll, and an open cell no longer moves its neighbours
- What you unfold on a page, such as an older release under What’s new, stays open when the page refreshes itself
- A page that loads very many files at once no longer loses some of them, and hardly ever hangs right after a settings change

### Security

- Only LocalSites can change the list of allowed programs: a list another program wrote lets nobody in
- Mac: the app sends saved passwords and keys only to a service signed as LocalSites, so a program that takes the service's place gets nothing

## 1.10.3 (2026-12-24): php never waits for permission

### Improved

- Permission cards ask one plain question, say each thing once and tell you when to deny

### Fixed

- Running php in the terminal, an editor or Valet no longer brings up a permission card or waits up to 90 seconds for an answer

## 1.10.2 (2026-12-24): LocalSites starts without a wait again

### Fixed

- Mac: in 1.10.1, opening LocalSites could take 90 seconds, with sites and MySQL off and saved passwords shown as locked; it starts at once again
- When an AI app can't connect, the message always gives the real reason

## 1.10.1 (2026-12-23): Updates go straight to the newest version

### Improved

- An update always goes to the newest version, even when the app had found an older one earlier, and Check again is on every update

### Fixed

- AI apps that were connected before an update keep working after it; they got "unauthorized" until they were restarted
- Mac: after an update, the previous version could open again by mistake and run your sites; it can't any more, and Switch back still works
- Mac: the app replaces a background service that is older than itself

## 1.10.0 (2026-12-22): Passwords only LocalSites can read, and Linux without the app

### New

- Renew login gives a database login LocalSites made a new password when its saved copy is lost, from Databases or with localsites db renew-login
- Windows: PHP 7.4 to 8.3 is installed when a project needs one

### Improved

- Mac: after installing LocalSites by hand, the app explains first and macOS then asks you once to unlock your saved passwords; Deny changes nothing
- A new page in the docs says where each password lives on each system and how to get it back
- What's new is shorter: the version you're on is open, the five before it take one line each, and older releases sit behind one more line

### Fixed

- Linux: without the desktop app open, every command waited and then failed; now an unknown program is turned away at once and let in by typing its name in localsites connections allow

### Security

- Mac: your saved passwords now live in one encrypted file whose key only LocalSites can read, and an update hands that key to the new version without asking you
- Secret values from a project's .env are replaced with [secret NAME] in site logs, problem reports and the debug bundle
- Windows: passwords LocalSites makes are kept in Credential Manager instead of a file
- Windows: programs LocalSites doesn't know are turned away until you let them in with localsites connections allow

## 1.9.1 (2026-12-21): The window's close and minimize buttons work again

### Fixed

- Mac: the red and yellow buttons at the top left of the window close and minimize it again. A click on them was taken as the start of dragging the window

## 1.9.0 (2026-12-21): Pull requests in worktrees, and backups before your data changes

### New

- Open a GitHub pull request in its own worktree, by its number or from a list. It starts switched off, and one from a fork gets no .env and no packages unless you tick them
- LocalSites backs up its own MySQL and PostgreSQL databases before row edits and queries that change data, and one click puts the old data back
- Backups of PostgreSQL databases can be listed and restored, and restoring makes a backup first
- A worktree of a WordPress project can have its own copy of the database, with its own wp-config.php and address
- You can stop a setup that is running. The step it is on finishes cleanly, what is done stays done, and Fix these continues with the rest
- A problem report you dismiss is kept for 30 days: Show dismissed lists them and Restore brings one back
- Settings has a Connections page: every program that asked to use LocalSites, whether it is verified, what it may do, and when it last connected, with Allow, Deny, Passwords, Forget and Reset connections. After you answer a connection request, a Change in Settings link takes you there

### Improved

- Ubuntu: the package brings in sqlite3, and the health check now says when a project's dev server can be reached from your network
- Closing the New project window while it works leaves a progress entry: Show progress reopens the same job with its steps and log, and when it ends the entry offers Show project, or Retry for the step that failed
- An approval you didn't answer in time is kept in Notifications as "Missed: …" with the time, so you can see what was asked and ask again
- Stop sharing asks first: the link stops working at once, and sharing again gives a new link
- Disconnecting Zed, whose settings are kept by hand, shows the exact lines to remove and where they are, with a Copy button, instead of an error
- A password prompt you cancel during setup says exactly what wasn't set up and why, with Try again, and nothing is marked done that wasn't

### Fixed

- Apache no longer crashes after about 125 changes to projects or settings, or when a change lands just as it starts. Sites used to stop answering for a moment
- Typing in a field is no longer lost when the page refreshes at that moment
- A .env that has the same key twice is changed in both places. Before, the old value could win, so a worktree with its own database copy could keep using the main project's database
- Adding a projects folder works when another one in the list is missing, such as on a new computer or with a drive unplugged
- A file in a project that never ends, such as a link to a device, no longer makes LocalSites hang
- AI apps show as connected only when LocalSites has checked, as the app would, that their settings start it and it answers. Otherwise Settings says what's wrong
- Overview checks again, quietly, when the services finish starting, so results taken during startup don't stay on screen

### Security

- If LocalSites loses its MySQL root password, Settings → MySQL → Root password → Change… sets a new one. Your databases and the logins your projects use stay as they are
- Agents and scripts need your approval for every way of changing where your projects are
- A query on a SQLite file that isn't allowed to change data can no longer write to another file
- Filling in .env for a new project no longer follows a link out of the project
- LocalSites is built with a newer Go, which fixes a known weakness: a project that misbehaves could make LocalSites use a lot of processor time
- Each release comes with a list of every library it is made of, so you can check them yourself
- Programs LocalSites hasn't seen before must be allowed in LocalSites before they can use it, and passwords go only to programs you allow

## 1.8.4 (2026-12-21): Private project files stay private

### Security

- Private files in PHP projects, such as .env and the Git folder, could be opened through the project's address in some cases. They can't be any more. If you shared a project through a public link, change the passwords in its .env

## 1.8.3 (2026-12-19): Steadier worktrees, services and data filters

### Improved

- Copying a PostgreSQL database for a worktree keeps its owner, and says which apps are using the database when it can't be copied
- The menu of a service on the Overview page stops only that service; it starts again when a project needs it

### Fixed

- A service left running from 1.8.1 after installing a new version by hand is stopped first, so two never run on the same data
- Data browser: typing in a filter is no longer cut off when the rows reload, and a slow older answer no longer replaces newer rows
- The PHP row on the Overview page counts only the projects PHP serves, and says Stopped when it is
- Git commands in your terminal no longer fail now and then because LocalSites was reading the same repository

### Security

- Agents and scripts can no longer get around the approval that some settings need, such as a project's start command
- Values in a project's localsites.yaml are checked before they are used, and it can't take the address of another project that is switched on

## 1.8.2 (2026-12-13): One background service at a time

### Fixed

- LocalSites no longer starts a second copy of its service when macOS clears its cache folder, which made Apache and MySQL stop with “stopped unexpectedly”

## 1.8.1 (2026-12-11): Safer Git, database imports and exports

### Fixed

- A database copy that doesn't match its source now makes localsites import exit with an error, not only print it
- localsites folders remove on the last folder now says at least one must stay, instead of silently doing nothing
- The “is running” notification is only sent once the site actually answers
- Renaming a project no longer moves the logs of another project whose name starts the same (shop and shop-archive)
- Copying a PostgreSQL database works while the data browser has that database open
- A PHP constraint like >=8.2 <8.4 now needs every part to fit, so a project gets PHP 8.3, not 8.4; ranges like 8.1 - 8.3 work too
- Sharing a project served by nginx reaches nginx, not Apache
- localsites which-php no longer picks a project with no folder
- Pre-release versions compare by number (beta.9 is older than beta.10)
- A nightly update that restarts the app opens its window when there is no tray icon to bring it back from
- Clicking a notification after the window was hidden for a while opens the right place
- Notification buttons work from the first notification after the app starts
- If the first start of a new MySQL died before setting the root password, the next start sets it; a failed MySQL setup leaves no half-made data folder
- Exporting a database to a drive that can't hard-link (exFAT, FAT, a network share) keeps the export
- Sharing a project twice at the same moment no longer starts two tunnels
- Passwords and tokens in logs and problem reports are hidden in more formats
- On Linux, a changed secret no longer returns the old one from the keyring
- Discarding changes in Git works for file names with special characters
- Importing a PostgreSQL dump whose COPY rows start with “use” no longer breaks
- A git worktree keeps its own on or off switch when you reset it to follow its project
- PHP in the terminal now connects to the project's LocalSites MySQL when the project's config says localhost
- Background git fetch skips repositories whose own git config runs a program (a credential helper command or core.gitProxy)
- Group headers in the project list are solid: rows no longer show through them while you scroll

## 1.8.0 (2026-11-29): Worktrees in your projects, Git in the app, and new projects from Git

### New

- Typing php or composer in a project folder uses that project's PHP version. Run localsites shell-setup once and add the line it prints to your shell startup file
- localsites use 8.3 sets the PHP version of the project you are in, and localsites which-php shows which PHP a folder gets. Neither needs the app to be open
- Every git worktree of a project is its own site at branch.project.test, with the project's settings. localsites worktree add shop feature/x makes one, and the project's Git tab has New worktree and Remove worktree
- A worktree shares the project's database; the .env is copied with its own APP_URL, and Composer packages install in the background
- The Mac app now carries the localsites command. Settings → Advanced → Terminal sets up localsites, php and composer for your terminal with one PATH line
- A notification tells you when a project you switched on is running; click it to open the site. Turn it off in Settings → Notifications
- A project whose .env has an APP_URL that isn't its real address (http://, or localhost) shows it, with a button to set APP_URL to https://<domain>. The old .env is backed up and restore-env undoes it
- A worktree can copy the project's database (worktree add shop feature/x --copy-db): a copy named shop_feature_x, with its own login, and the worktree's .env points at it. A worktree can also check out a remote branch such as origin/feature-x
- localsites worktree status shows each worktree's commits ahead and behind, changed files, commits not pushed and whether it is merged. Removing one can delete its branch and its database copy (backed up first), and prune forgets worktrees whose folders you deleted by hand
- Open a project in your terminal from its row, with the T key, or from the command launcher
- A project's health check runs by itself when you open its page or switch it on, and shows a green or red chip on the page and in the list
- The Git page can commit chosen files, push or publish a branch, stash, restore a stash, discard changes and show a file's diff. The panel shows one button: Pull, Push, Publish or Commit. ⇧G opens the Git menu, with a link to open a pull request
- Pulling with uncommitted changes offers to stash, pull and restore them; a push the remote refuses offers to pull first; switching branch with changes offers Stash and switch or opening the branch as a worktree
- LocalSites fetches the remote of every project every 10 minutes and never pulls. Turn it off in Settings → General
- AI agents can use git.push, git.commit, git.stash, git.stash_pop, git.stash_list, git.diff and git.discard; discarding asks the person first. git.pull stashes only when told to
- Anything that takes you to another place, such as the command palette, a project's All logs or a notification, leaves a Back to button that returns to the exact page you were on
- New project wizard: start from nothing (Laravel, WordPress, Next.js, PHP or plain HTML), from a Git repository or from a folder you already have. It shows each step, a failed step can be retried, and you can close the window while it works
- localsites new shop --type laravel makes a project from the terminal, also from a repository (--git <url>) or a folder (--folder <path>), and prints each step
- AI agents can use projects.probe_git, projects.new, projects.new_status and projects.new_retry; starting a project asks the person first. Only the person can read a WordPress admin password, with Copy password

### Improved

- A project warns when its composer.json asks for a different PHP than it uses, with a button to switch to one that fits
- A project's worktrees now live inside it: one row with a branch pill that opens them, a branch switcher on the project page, a New worktree dialog that shows each step, and a Remove dialog that lists what would be lost. B opens the switcher
- Switching a worktree on or off no longer counts as giving it its own settings, so it keeps following its project
- Creating a worktree now waits until its address answers before it says Ready
- The command launcher lists one entry per project that opens its actions, and finds Restart PHP, Open Mailpit and every Settings section
- A project's page has a strip of shortcuts at the top (Logs, Database, .env, php.ini, Share, Terminal, Editor), and rarely changed fields sit under Advanced
- Imports, exports, backups, restores, installs and new worktrees show one progress notice with the time so far; errors stay until you dismiss them
- Clearer wording: projects instead of sites, one name for the per-project Health check, and MAMP options only where MAMP is installed
- Overview: the duplicate services row is gone, and clicking a service offers restart, stop, start and its logs
- The setup checklist counts only the steps you need, lists the rest as optional, hides once a project runs, and comes back from the Help menu
- The project list works with a keyboard and screen reader: it is a list of options, status rings have text, and every icon button has a name
- A project's panel is a fixed header (on/off ring, address with copy, Open menu, a ⋯ menu, branch) over a short list of places: Settings, Database, Git, Logs, Share and Worktrees. Each place opens inside the panel; Esc, the back arrow or ⌘[ returns to the same row
- Needs attention lists every problem a project has in one place, each with the button that fixes it, and disappears when there is none
- Project settings read as plain text and turn into a control when you click them. In a worktree each row says it comes from the project, and Override and Reset work one setting at a time
- AI agents and scripts need your approval to commit or push, like other actions that can't be taken back
- The Mac app has one engine: the localsites command line tool is part of the app itself, so the app is smaller and the terminal commands start as fast as before
- php and composer in the terminal start faster: finding a folder's PHP version takes about 13 ms instead of 50
- The project list is calmer: the ring shows the status, with the reason on hover, and the branch, PHP version and database are one quiet line of text that the action buttons replace on hover
- The project's More menu (⋯) sits in its title bar, next to Favourite and Close
- A project that runs but has something to fix says Needs attention, not Error; Error now means it can't run
- The project's Open button sits next to its status, and Needs attention puts each fix right under its message

### Fixed

- Open in browser right after switching a project on waits until its address works, instead of showing "This site can't be reached"; the switch shows as starting until then
- Next.js projects whose middleware redirects (next-intl, auth) stay on their .test address instead of sending the browser to localhost and a port it can't reach
- A project that Valet serves while Valet's PHP isn't running no longer shows as running. It says so, and Serve with LocalSites switches it over at the same address
- Restart PHP, and restart in the Overview service menu, now restart only that service instead of every service (new services.restart for agents)
- The health check no longer reports problems that aren't real while LocalSites is starting: it waits for the project's address and for MySQL to be up before testing them
- The Git and worktree menu opens at once, even before the Git status has loaded, and Shift+G works on a worktree's page too
- The status ring's dot sits exactly in the middle

## 1.7.1 (2026-11-24): Back to Overview after an update

### Improved

- After an update LocalSites opens on Overview, with a notice that links to what changed. A normal restart still opens where you left off

## 1.7.0 (2026-11-24): A clearer look for approvals, logs, agent runs and data filters

### New

- Agent requests show as cards with the exact tool and its settings, and steps that can't be undone need the Approve button held for a moment
- Approve the same step for one project for ten minutes with a pass, shown with its time left and ended in one click
- The AI agents page lists every run with its status, live time and steps, with Undo where a change can be undone
- The data browser filters with nested rules (and, or, groups) and shows each filter as SQL, JSON or plain English
- Each project shows the database it uses, from its settings, .env or wp-config.php, and opens it in the data browser in one click

### Improved

- Logs stream live with level filters, search with highlights, a pause button, and repeats of the same error folded into one
- The Git history is a commit graph with a card for each commit, its branches, tags and changed lines
- Recent errors in a project are short and readable, one per row
- Theme settings pick an accent with a contrast check you can trust, and corners come in three sizes
- Notifications are grouped into tabs, and agent requests can be answered right there

### Fixed

- The setup checklist no longer flashes on screen while the app starts
- Every panel fits its space without text running over

## 1.6.1 (2026-11-19): Sharing passwords that are easier to pass on

### Improved

- A shared site with a password now tells you what visitors see: a sign-in box where they leave the username empty and type the password
- Copy the link and the password with separate buttons, so you can send them apart. Starting a share copies the link only

### Fixed

- Sharing again no longer swaps the password in the form for a new one, so the password on screen is the one visitors need

## 1.6.0 (2026-11-19): Safer agents, sharing with nothing to install, and a new look

### New

- Share a project through tunnl.gg, which uses the ssh already on your computer, so there's nothing to install. Cloudflare and bore are still one click away

### Improved

- Approve the same everyday action for 10 minutes. Request cards also show which agent is asking
- A new look built on shared design tokens, with figures in empty states and a pixel loader

### Fixed

- macOS no longer asks for folder access again after every update. You'll see the prompt one last time after this update
- Notifications always show the LocalSites icon, even before you open the app

### Security

- More agent actions now wait for your Approve: copying a database from another tool, installing dependencies or Homebrew software, taking over a Valet site, editing other agent apps' settings and switching Adminer on
- On a Mac, LocalSites now checks who is asking: only the signed LocalSites app can approve requests, so a script can't pretend to be it

## 1.5.0 (2026-11-19): Notifications you can find again, and Linux that updates itself

### New

- A bell in the status bar keeps every notification for 30 days: services that stopped, finished installs, agent requests, shares about to end, updates and problems. Click one to open what it's about
- Do Not Disturb from the bell (1 hour, until tomorrow, or until you turn it off), and a switch per kind in Settings → Notifications. Agent requests always show, since an agent waits for your answer
- macOS notifications have buttons: Approve or Deny an agent request, Extend or Stop a share that's about to end, Open logs after a crash
- Linux: the .deb and .rpm add the signed LocalSites repository, so later versions arrive with your normal system updates, signatures checked by apt and dnf
- Linux: LocalSites can also update itself from Settings → Updates, after one password prompt
- Linux: a tray icon with the same menu as the Mac menu bar, on desktops that show tray icons
- localsites notices lists notifications in the terminal; localsites notices quiet 60 turns on Do Not Disturb

### Improved

- A share now warns you 5 minutes before it ends, and can be extended (up to 24 hours)

## 1.4.0 (2026-11-18): Linux beta, your editor, and .test without Valet

### New

- LocalSites runs on Linux (beta): Ubuntu 24.04 and newer, Debian 12 and newer, and Fedora, on x86_64 and arm64. Install the .deb or .rpm from the release page; PHP, Apache, MySQL 8.4 and add-ons come from Homebrew, which LocalSites installs for you after one password prompt
- On Linux, .test domains, HTTPS and the web ports are set up from the same Setup card (systemd-resolved, the system and browser certificate stores), passwords are kept in your desktop keyring, notifications and start at login work, and closing the window leaves your sites running
- Choose your code editor and terminal: the Open buttons no longer guess. The first time, LocalSites asks which installed one to use and remembers it; change it in Settings, pick Make default in the Open menu, or choose Ask every time. localsites open and AI agents use the same choice
- Macs without Laravel Valet get working .test addresses with HTTPS: one Setup step sends .test to LocalSites and trusts its certificate (which can only sign .test names), with one password prompt. Ports 80 and 443 need no password at all
- Projects can be renamed (settings, logs and the address move along), hidden from LocalSites (the folder stays), or moved to the Trash after typing the project's name. A project's database is never touched by any of these

### Improved

- Importing from free MAMP and XAMPP finds the projects in htdocs, with MAMP's PHP version, instead of Apache's example hosts. The Import screen offers to add htdocs as a projects folder

### Fixed

- Menus close as soon as you click outside them, also on the window's drag areas, when you switch to another app, or click their button again
- Fixed: projects on PHP 7.2 or older couldn't run, because PHP-FPM before 7.3 refuses an option LocalSites always wrote. Every installed PHP version is now tested with the configuration LocalSites writes for it
- Fixed: Fix everything couldn't install some PHP versions from the shivammathur/php tap (php@8.5 needs other formulas from the same tap); the tap is now trusted as a whole
- Fixed: dev servers didn't find npm installed with Snap, Volta, Bun, nvm's default version or in your own folder

## 1.3.0 (2026-11-15): LocalSites sets itself up

### New

- Overview lists what LocalSites needs from Homebrew and isn't there or is broken: Apache, MySQL 8.4, PHP, Nginx when a project uses it, every PHP version your projects are set to, and installed PHP versions that can't start or can't load an extension. One click on Fix everything installs and repairs all of it in the background, and projects restart by themselves when it's done
- No Homebrew? Install Homebrew downloads Homebrew's official installer, checks that Apple has notarized it, and opens it
- localsites setup lists the same things in the terminal; localsites setup fix does them. AI agents get setup_status and setup_run tools, and setup_run waits for your approval

### Improved

- Repairs work even when Homebrew has removed the library an old PHP needs (icu4c@77, libjpeg 9): PHP is reinstalled against the current libraries, and PHP from the shivammathur/php tap is trusted first
- When some Homebrew files belong to root (an install once run with sudo), macOS asks for your Mac password once and LocalSites gives the files back, instead of the reinstall stopping half way
- Doctor shows a Repair or Install button on each fixable check, and suggests reinstalling instead of installing a library Homebrew no longer has

## 1.2.4 (2026-11-15): Doctor finds broken PHP installs

### Improved

- Doctor lists PHP versions that are installed but can't start, says which library is missing, how many projects use that version, and the command that fixes it
- Doctor names PHP extensions that fail to load (for example intl when icu4c is missing) instead of marking that PHP as fine

### Fixed

- A PHP build that can't start isn't started again for an hour, so macOS no longer saves a crash report every time LocalSites or a localsites command looks for PHP
- PHP logs no longer fill with "Unable to set php_admin_value 'xdebug.mode'" errors: Xdebug settings are only written where Xdebug is loaded

## 1.2.3 (2026-11-15): One LocalSites in your apps list

### Improved

- LocalSites appears under Developer Tools in the Apps list and Launchpad

### Fixed

- Copies LocalSites keeps for itself (downloaded updates, the version kept for switching back) no longer show up in the Apps list, Login Items or "Open with"

## 1.2.2 (2026-11-15): Notifications always show the LocalSites icon

### Fixed

- Notifications show LocalSites' name and icon even when the background service was started from the command line. Before, they showed a blank script icon in that case

## 1.2.1 (2026-11-14): Clearer approval requests

### Improved

- Approval requests and notifications say "A script or command" when the request didn't come from an AI agent, for example a localsites command run without a terminal
- Recent activity shows such calls as "Script" instead of "Unknown"

## 1.2.0 (2026-11-14): AI agents ask first, and imports can't run anything

### Fixed

- AI agents started with --allow-secrets can use the database tools again

### Security

- AI agents now need your approval to set a project's start command or environment variables, export or import a database, edit a project's .env, or change where projects live, start at login, problem reports or updates. Before, an agent tricked by a project file could run a command on your Mac without asking
- Scripts and programs that call localsites without a terminal (including agents with a shell) wait for the same approval
- Importing a .sql file can no longer run commands on your Mac. SQLite imports use sqlite3's safe mode, PostgreSQL imports switch psql's own commands off and run without superuser rights
- MySQL imports run with the database's own login, so a file can't delete or change your other databases or create logins. DEFINER and GTID lines that need admin rights are removed, so mysqldump files still load
- The PostgreSQL add-on now needs a password for connections over the network port, so other users and programs on this Mac can't log in as its admin. The Services page shows the new settings to copy; update projects that use it
- New MinIO setups get a random password instead of a fixed one (existing MinIO data keeps its login)
- "Connect database" keeps its .env backups in LocalSites' own folder, outside the project, and won't write through a link planted in a project
- Shared sites: the site sees the visitor's address instead of 127.0.0.1, so "localhost only" pages stay closed; the share password isn't passed on to the site; visitors with the right password get in even while someone is guessing
- Suggested share passwords are much stronger (four words and a number), typed ones need 8 characters, and bore shares always need a password
- Exports never follow links or replace a file that appeared meanwhile, and stay inside your home folder
- Automatic problem reports leave out log lines, and the debug bundle leaves out saved connections and web access logs and lists its files before you send it
- SSH tunnels go through a private socket, remote PostgreSQL connections are encrypted by default (with a setting for servers without TLS), and read-only queries can't write files or end other sessions
- Doctor warns when Valet's certificate key is readable by other users or a dev server is reachable from the network
- Passwords for MySQL tools no longer go through the environment, and git commands from the app never run a project's hooks

## 1.1.0 (2026-11-09): Update when it suits you, and a badge for what needs you

### New

- When an update is ready, LocalSites asks whether to restart now or install it when you quit
- The Dock icon shows a badge with how many things need you: folders waiting for access, failed Doctor checks, projects with a problem, agent requests, problems to look at, and an update waiting to be installed

### Improved

- While an update downloads, you can pick between restarting as soon as it's ready or installing it when you quit
- "Install when I quit" works with any update setting, not only the automatic ones
- Overview → Needs attention lists every one of them and says what the Dock number is made of, and the menu bar menu starts with the same summary
- macOS asks once whether LocalSites may show the badge. If you said no earlier, turn on "Badge application icon" in System Settings → Notifications → LocalSites

## 1.0.2 (2026-11-09): Notifications with the LocalSites icon

### Improved

- The first time you open this version, macOS asks whether LocalSites may send notifications. Click Allow to keep getting update and problem alerts

### Fixed

- Notifications now come from LocalSites itself and show its icon, instead of looking like they came from Script Editor

## 1.0.1 (2026-11-09): Clearer wording

### Improved

- The data browser shows row ranges as "1 to 12 of 12"
- Storage settings say "Nothing to clean" where they used to show a lone dash
- A project with no Git branch shows "none" instead of a dash
- Read-only database errors read as two plain sentences
- The export option now says compressed files are usually 5 to 10 times smaller
- Skipped checks in localsites doctor are marked with a plain hyphen

## 1.0.0 (2026-11-09): The first release for macOS

### New

- LocalSites is ready for everyday use on macOS: projects, PHP versions, HTTPS domains, databases, sharing, Git and AI agents in one app
- A new app icon, with the macOS 26 Liquid Glass look, plus a matching menu bar icon and sidebar logo

### Improved

- Recent activity: times stay on one line, actions are described in plain words, and repeats are counted (×3) instead of listed again

### Fixed

- Adminer: clicking it again while it is being set up no longer starts a second setup
- Database names can no longer start with a dash
- Buttons no longer show an icon's name as text when the icon is missing

### Security

- Shared sites: the limit on wrong passwords can no longer be dodged by faking where a visitor comes from

## 0.16.0 (2026-11-02): Database tools for every database

- Databases: each row has Open and a ⋯ menu, so the page never spills sideways
- Export a database to .sql or .sql.gz: structure and data, structure only, or data only
- Import a .sql, .sql.gz or .zip file. Lines that would create or switch to another database are skipped, so everything lands where you chose
- Backups and restore, Duplicate, Empty and Delete. Anything that removes or replaces data is backed up first; Delete asks you to type the name
- PostgreSQL add-on: its databases are listed under Databases with the same tools, and each opens in the data browser
- Data browser: Export and Import for any connection (MAMP MySQL, remote MySQL/MariaDB over SSH, PostgreSQL, SQLite). Export only reads; import needs a connection that allows changes and saves what is there first
- Problem reports: when a DNS or ad blocker stops the report server, LocalSites says so and how to allow it, instead of failing

## 0.15.0 (2026-11-02): Problems: see what went wrong, report it if you want

- Settings → Problems lists crashes of the app or the background service, services that stopped unexpectedly or kept crashing, failed installs and updates, and errors in the app, with the details needed to fix them
- Problem reports are off by default. Choose Ask me (review each report first) or Automatic; you can also just copy a report into a GitHub issue
- Every report is cleaned before you see it: passwords, tokens, e-mail and IP addresses and your user name are removed, and project names become codes
- Optional: attach a debug bundle, cleaned the same way
- Readable text: the Filter badge, quiet text and placeholders now have enough contrast in both themes; settings pages no longer spill sideways

## 0.14.0 (2026-11-02): Quieter in the background

- The app and the menu bar no longer ask the service for news every few seconds: the service tells them when something changes, so changes show at once and an idle LocalSites does nothing
- A window left in the menu bar, minimized or hidden for 3 minutes unloads its page and stops all of its timers; it comes back on the same tabs when you open it. Never while something is unsaved
- Fixed: tests that could fail on a busy Mac

## 0.13.0 (2026-11-02): Updates inside the app: opt-in, signed, with a way back

- Settings → Updates: check now, or let LocalSites check once a day (off until you turn it on; only the public release list is read)
- Choose what happens: tell me, download and install when I quit, or install automatically at night
- Download and install in one click: LocalSites restarts by itself and projects pause for a few seconds. Release notes and security fixes show before you install
- Every update is signed. The signature, the checksum and the new app itself are checked before anything is replaced; a bad download is deleted
- The previous version is kept: switch back in one click. Settings are backed up before every update
- Stable or beta channel; skip a version you don't want; the menu bar and the help button show when an update is waiting

## 0.12.0 (2026-11-01): Lighter and safer: MySQL sleeps, Storage page, safer shares

- LocalSites MySQL uses about 65% less memory (486 → 172 MB) and less disk, and it starts only when a project, Adminer or Data needs it. After 20 minutes unused it stops (Settings → MySQL → Keep running to turn this off)
- Apache and PHP keep fewer idle processes
- Settings → Storage shows what uses disk space (databases, add-on data, backups, logs, .env backups) with clean-up buttons
- Shares have a password by default; “No password” must be chosen on purpose. After 10 wrong passwords in 10 minutes a visitor is refused for a while, and dotfiles (.env, .git) are never served. The share box shows visits and refused attempts
- The app's page only loads its own files (Content-Security-Policy)
- Fixed: PHP workers could keep running after a project or test stopped

## 0.11.0 (2026-10-28): Menu bar, notifications, update check

- Menu bar icon: running projects open in one click, shared sites, agent requests waiting for approval, restart services, open or quit LocalSites
- Closing the window keeps LocalSites running in the menu bar
- Notifications when a service had to be restarted after a crash and when an install finishes
- Settings → What's new → Check now looks for a newer release on GitHub

## 0.10.0 (2026-10-28): PostgreSQL, search and storage add-ons; GitHub status; smarter agents

- New add-ons: PostgreSQL (set up on first start, browsable in Data), Meilisearch (search) and MinIO (S3-compatible storage), with settings for every stack
- Git panel: the open pull request and latest CI run for the current branch on GitHub (works with SSH host aliases)
- AI agents: a one-call project summary (no secrets), project summaries and logs as MCP resources, and ready-made prompts to diagnose or explain a project

## 0.9.0 (2026-10-28): Nginx, Xdebug, PHP extensions, MySQL root password

- Serve any PHP project with Nginx instead of Apache (pretty URLs fall back to index.php; dotfiles stay private)
- Xdebug per project: switch it on for the project you're debugging; others stay fast. LocalSites loads Xdebug only in its own PHP, never changing your php.ini
- Settings → PHP lists each version's extensions
- Change the LocalSites MySQL root password (random and strong by default); everything keeps working and it stays in the keychain

## 0.8.0 (2026-10-28): AI agents: connect in one click, approve risky actions

- Settings → AI agents: connect Claude Desktop, Claude Code, Cursor, VS Code and Windsurf in one click; the config file is backed up first and only the LocalSites entry changes. Zed gets a copyable snippet
- Risky agent actions (stop services, share a site, save data edits, empty a cache) wait for you to click Approve in the app, with a macOS notification; agents can't approve themselves
- Agents no longer pass a confirm flag themselves; the decision is always yours

## 0.7.0 (2026-10-28): Open in your apps, Adminer, steadier service

- Open a project in the editors, terminals, git apps and browsers you have (VS Code, Cursor, Zed, PhpStorm, iTerm2, Warp, Ghostty, GitHub Desktop, Fork…); pick your editor and terminal in Settings
- Open a database in TablePlus or Sequel Ace with the details filled in; the password goes to your clipboard, never on a command line
- Adminer at adminer.test: a checked copy is downloaded the first time; sign in with a database's own login
- The service never freezes on a macOS folder-permission prompt: the folder is shown as waiting and is picked up after you click Allow; running projects keep running
- Background refreshes only redraw what changed, so clicks are never lost

## 0.6.0 (2026-10-27): Share a site on the internet

- Share a running project through a free tunnel (Cloudflare quick tunnel or bore), no account needed
- Each share has its own gateway: optional password, only that one site is reachable, redirects use the public address
- Shares stop by themselves after 15 minutes to 24 hours; the status bar shows what is live; stop any time
- Tunnel clients install with one click (Homebrew), like add-ons
- CI on GitHub: lint, unit tests and build on every push

## 0.5.0 (2026-10-27): Add-ons for any language

- Add-ons in Services: Mailpit (catches outgoing email), Valkey, Redis and Memcached. Install with one click; Homebrew runs in the background and the app shows the command first
- PHP mail() goes to Mailpit automatically while it is on; the inbox opens at mail.test
- Connect a project: ready-to-copy settings for Laravel, Node / Next.js, Django, Rails or any language
- Flush a cache, send a test email, change ports and options; Doctor checks every add-on you switch on
- Native Mac window: double-click the title bar to zoom, ⌃⌘F full screen, Window menu, no white flash or lag while resizing
- A shared design system (docs/DESIGN.md) so every screen and service looks the same
- Connect to LocalSites MySQL: copy-paste settings for Laravel, Node / Next.js, Django, Rails, WordPress, PHP, the terminal and GUI apps, with the real port, socket and each database's own login
- Ports and addresses: one table in Services with every address LocalSites uses, each copyable
- Narrow windows: a project opens full width with its properties as chips under the title
- Smoother window resizing (about 1 ms of layout per frame instead of 7 ms)

## 0.4.0 (2026-10-27): Git, safe editing and a calmer, faster app

- Filters: Filter → Type, Status, Folder, Group, Git account or PHP version, shown as chips you can change or remove; Display options for grouping, ordering and which properties show
- Nested sidebar: folders open into their groups, Databases lists each database and opens it in the data browser
- Data browser View and Edit modes: edits are staged in the grid, you review the exact SQL, and everything is saved in one transaction (nothing is saved if a row changed meanwhile)
- Git panel per project: changed files, ahead/behind, fetch, fast-forward pull, branch tree, switch and create branches (refused when you have uncommitted work), commit graph
- Per-project environment variables and php.ini overrides; Docker projects (any command and the port it publishes)
- Serve a Valet site with LocalSites in one click, without editing Valet's settings
- SSH tunnels for remote databases (your own ssh keys), SQL history and autocomplete, CSV export to a file
- Smooth panel, menu and dialog animations; the layout adapts down to phone-width windows
- Uses less CPU: project scans and PHP detection are cached and the app refreshes less often in the background; logs are rotated at 10 MB

## 0.3.0 (2026-10-27): Every project, every folder

- Add as many projects folders as you like, each with a label; group folders (one per git account) are found automatically
- Laravel, WordPress, Next.js, Node and plain PHP detected; Laravel gets public/ and the PHP version its composer.json asks for
- Run anything with a custom command ({port} is filled in): Python, Ruby, Go, Rust…
- Next.js and Node dev servers behind https://name.test, restarted if they crash; busy ports move automatically
- Git branch and account (GitHub, GitLab, Bitbucket or your SSH aliases) on every project; group by folder, account or type
- Sites Laravel Valet already serves show up as “Served by Valet”
- A new Overview and empty states

## 0.2.0 (2026-10-26): Settings, database browser, What's new and a cleaner interface

- Data: a TablePlus-style browser for MAMP PRO MySQL, LocalSites MySQL, any MySQL/MariaDB, PostgreSQL and SQLite with tables, rows, structure and SQL
- Every database connection starts read-only; changes need an explicit switch and are blocked by the server otherwise
- Settings you can edit: projects folder, start at login, domains and ports, PHP defaults, MySQL port
- Connect a project to its copied database in one click (.env is backed up first, with undo)
- Help menu with What's new, debug bundle, status and keyboard shortcuts
- Lucide icons and the Inter font, bundled for offline use; consistent spacing, focus rings and dialogs
- Activity feed showing what the app, CLI and AI agents changed

## 0.1.0 (2026-10-26): First working version on macOS

- Apache with .htaccess, one PHP pool per project, PHP 7.4 to 8.5 per project
- MySQL 8.4 LTS with a separate login per project, passwords in the Keychain
- Copy databases from MAMP PRO read-only, verified row by row
- Doctor, connection checks, debug bundle and an MCP server for AI agents
- Desktop app with tabs, command palette and keyboard shortcuts
