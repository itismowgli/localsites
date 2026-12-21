# Your passwords: where they live and how to get them back

LocalSites makes most passwords for you and saves them. You rarely type them. This page says where each one is kept,
who else on your computer can read it, and what to do if one is lost.

## The passwords

| Password | Made by | Where you find it |
|---|---|---|
| MySQL root | LocalSites, random | Settings → MySQL → Root password |
| A project's database login | LocalSites, one per database | Databases → Connect |
| PostgreSQL add-on | LocalSites, random | Kept by LocalSites for you |
| MinIO add-on | LocalSites, random | Kept by LocalSites for you |
| Other databases you connect to | You | Saved the first time you enter it |
| A sharing password | You, or a suggested one | Shown when you start the share |

## Where they are kept

- **macOS.** One encrypted file (`passwords.enc`, in LocalSites' settings folder). The key that opens it is in your login
  Keychain, and only LocalSites can read it. This applies to the signed builds you download. A build made by hand keeps
  passwords in the Keychain the older way, where any program running as you can read them.
- **Linux.** Your desktop keyring (GNOME Keyring or KWallet). With no keyring running, an owner-only file
  (`secrets.json`, mode `0600`) in LocalSites' settings folder. It moves into the keyring once one is available.
- **Windows.** Windows Credential Manager, kept for your Windows user. Another Windows account or a copied disk can't
  read it.

## Who else can read them

- **macOS.** Only LocalSites can read the key, so other programs can't open the password file.
- **Linux and Windows.** Other programs running as you can read them. This is how those systems work. A program
  that asks LocalSites for a password gets it only if you allowed that program and let it see passwords
  (Settings → Connections); otherwise you are asked each time.

Passwords are passed to tools through stdin or a pipe, never as command-line arguments.

## Backups

A LocalSites database backup or export is the SQL of one database: its tables, routines, triggers and events. It has no
MySQL users and no passwords. The password store is not part of any LocalSites backup or export, so a backup of your data
does not bring your passwords back. Copying `passwords.enc` alone doesn't help either, because it needs the Keychain key.

## If you lose one

- **MySQL root.** Settings → MySQL → Root password. LocalSites restarts MySQL once and sets a new password. Your data is
  not touched.
- **A project's database login.** Databases → Renew login, or `localsites db renew-login <name>`. The old password stops
  working and you approve the change. Update the project's `.env` if it holds the old one.
- **PostgreSQL and MinIO.** LocalSites uses them itself and keeps them in the store. You are not meant to type them.
- **Passwords you typed.** Type them again. LocalSites can't make a new one for a database it doesn't own.
- **A sharing password.** Stop the share and start a new one.
- **macOS after installing by hand.** The app shows a note, "Your saved passwords are locked". Press Unlock. macOS asks
  once for your Mac login password: choose Always Allow. LocalSites never sees what you type.

An update keeps your passwords on its own. The old version hands the key to the new one while it starts, so the Mac
doesn't ask.
