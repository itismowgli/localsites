package engine

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/localsites/localsites/internal/config"
	"github.com/localsites/localsites/internal/gitops"
)

// A WordPress worktree with its own copy of the database. The project's login and address are in
// wp-config.php and in the database, so the worktree gets a wp-config.php of its own (an existing one is
// never changed) and the main site's address is replaced in the copy.

// wpConfig is a project's wp-config.php whose login can be replaced for certain.
type wpConfig struct {
	text, database, prefix string
	logins                 map[string][][]int // DB_NAME, DB_USER, ...: where each value is in text
	sample                 []byte             // write this wp-config-sample.php with new keys instead of the project's file
}

const phpString = `'(?:[^'\\]|\\.)*'|"(?:[^"\\$]|\\.)*"`

var (
	wpLogin     = regexp.MustCompile(`\bDB_(?:NAME|USER|PASSWORD|HOST)\b`)
	wpLiteral   = regexp.MustCompile(`(?i:\bdefine)\s*\(\s*['"](DB_(?:NAME|USER|PASSWORD|HOST))['"]\s*,\s*(` + phpString + `)\s*[,)]`)
	wpDefined   = regexp.MustCompile(`(?i:\bdefined)\s*\(\s*['"]DB_(?:NAME|USER|PASSWORD|HOST)['"]\s*\)`)
	wpPrefixAny = regexp.MustCompile(`\btable_prefix\b`)
	wpPrefix    = regexp.MustCompile(`\$table_prefix\s*=\s*['"]([A-Za-z0-9_]+)['"]\s*;`)
	wpMultisite = regexp.MustCompile(`\b(MULTISITE|DOMAIN_CURRENT_SITE)\b`)
	wpIncludes  = regexp.MustCompile(`(?i)\b(include|require)(_once)?\b|\beval\b`)
	wpSettings  = regexp.MustCompile(`(?i:\brequire_once)\s*\(?\s*ABSPATH\s*\.\s*['"]/?wp-settings\.php['"]`)
	wpReadsEnv  = regexp.MustCompile(`(?i)\bgetenv\b|\$_(ENV|SERVER)\b|\bdotenv\b|\benv\s*\(`)
)

// phpCode is PHP source with its comments blanked out, at the same length so positions still match.
func phpCode(src string) (string, error) {
	odd := errors.New("wp-config.php is written in a way LocalSites can't follow")
	end := len(strings.TrimRight(src, " \t\r\n"))
	if strings.HasSuffix(src[:end], "?>") {
		end -= 2
	}
	if !strings.HasPrefix(src, "<?php") {
		return "", odd
	}
	out := []byte(src)
	for i := 5; i < end; {
		rest := src[i:end]
		n := 1
		switch {
		case strings.HasPrefix(rest, "?>"), strings.HasPrefix(rest, "<<<"), rest[0] == '`':
			return "", odd
		case rest[0] == '\'' || rest[0] == '"':
			for n < len(rest) && rest[n] != rest[0] {
				if rest[n] == '\\' {
					n++
				}
				n++
			}
			if n++; n > len(rest) {
				return "", odd
			}
		case strings.HasPrefix(rest, "/*"):
			e := strings.Index(rest[2:], "*/")
			if e < 0 {
				return "", odd
			}
			n = e + 4
		case rest[0] == '#' || strings.HasPrefix(rest, "//"):
			if n = strings.IndexAny(rest, "\r\n"); n < 0 {
				n = len(rest)
			}
			if strings.Contains(rest[:n], "?>") { // ends PHP even inside a comment
				return "", odd
			}
		}
		if rest[0] == '#' || strings.HasPrefix(rest, "//") || strings.HasPrefix(rest, "/*") {
			for j := i; j < i+n; j++ {
				out[j] = ' '
			}
		}
		i += n
	}
	return string(out), nil
}

// readWPConfig refuses every config whose copy might still reach the project's own database: every
// mention of the login must be a plain define() it can replace, and no other file may be loaded.
func readWPConfig(b []byte, project string, port int) (*wpConfig, error) {
	c := &wpConfig{text: string(b), logins: map[string][][]int{}}
	code, err := phpCode(c.text)
	if err != nil {
		return nil, err
	}
	if wpMultisite.MatchString(code) {
		return nil, errors.New("WordPress multisite databases can't be copied for a worktree yet")
	}
	if strings.Contains(code, project+"/") || len(wpIncludes.FindAllString(code, -1)) != len(wpSettings.FindAllString(code, -1)) {
		return nil, errors.New("wp-config.php loads other files, so a copy could still use the project's database")
	}
	found := wpLiteral.FindAllStringSubmatchIndex(code, -1)
	for _, f := range found {
		key, v := code[f[2]:f[3]], code[f[4]+1:f[5]-1]
		c.logins[key] = append(c.logins[key], f[4:6])
		switch {
		case key == "DB_NAME" && c.database != "" && c.database != v:
			return nil, errors.New("wp-config.php names more than one database")
		case key == "DB_NAME":
			c.database = v
		case key == "DB_HOST" && v != "localhost" && v != fmt.Sprintf("localhost:%d", port) && v != fmt.Sprintf("127.0.0.1:%d", port) && (v != "127.0.0.1" || port != 3306):
			return nil, errors.New("only databases in LocalSites' MySQL can be copied; wp-config.php uses " + v)
		}
	}
	if len(c.logins) != 4 || len(wpLogin.FindAllString(code, -1)) != len(found)+len(wpDefined.FindAllString(code, -1)) {
		return nil, errors.New("the database login isn't written out in wp-config.php, so LocalSites can't make one for the worktree")
	}
	m := wpPrefix.FindAllStringSubmatch(code, -1)
	if len(m) != 1 || len(wpPrefixAny.FindAllString(code, -1)) != 1 {
		return nil, errors.New("$table_prefix isn't written out once in wp-config.php")
	}
	c.prefix = m[0][1]
	return c, nil
}

// copyFor is the config with another login, and the new address where the old one is written out.
func (c *wpConfig) copyFor(cr Credentials, oldDomain, newDomain string) ([]byte, error) {
	if c.sample != nil {
		out, err := buildWPConfig(c.sample, fmt.Sprintf("%s:%d", cr.Host, cr.Port), cr.Database, cr.User, cr.Password, newSalt)
		if err == nil && !wpPrefix.Match(out) {
			err = errors.New("wp-config-sample.php has no $table_prefix line")
		}
		return wpPrefix.ReplaceAllLiteral(out, []byte("$table_prefix = '"+c.prefix+"';")), err
	}
	type edit struct {
		at []int
		to string
	}
	var edits []edit
	for key, v := range map[string]string{"DB_NAME": cr.Database, "DB_USER": cr.User, "DB_PASSWORD": cr.Password, "DB_HOST": fmt.Sprintf("%s:%d", cr.Host, cr.Port)} {
		for _, at := range c.logins[key] {
			edits = append(edits, edit{at, phpQuote(v)})
		}
	}
	slices.SortFunc(edits, func(a, b edit) int { return b.at[0] - a.at[0] }) // last first, so positions stay right
	out := c.text
	for _, e := range edits {
		out = out[:e.at[0]] + e.to + out[e.at[1]:]
	}
	return []byte(strings.ReplaceAll(out, "//"+oldDomain, "//"+newDomain)), nil
}

// wpCopyPlan decides, before anything is copied, how the worktree at path gets its own database.
// nil without an error: not a WordPress config, or one that reads .env, which the usual way handles.
func wpCopyPlan(parent SiteView, path string, port int) (*wpConfig, error) {
	if parent.Type != KindWordPress {
		return nil, nil
	}
	if b, err := config.ReadProjectFile(filepath.Join(path, "wp-config.php")); err == nil {
		code, err := phpCode(string(b))
		if err != nil {
			return nil, err
		}
		if wpLiteral.MatchString(code) || !wpReadsEnv.MatchString(code) {
			return nil, errors.New("this branch has its own wp-config.php, which names its database. LocalSites doesn't change that file, so a copy wouldn't be used")
		}
		if projectEnv(path, "") == nil {
			return nil, errors.New("this branch has its own wp-config.php, and there is no .env with database settings to point at a copy")
		}
		return nil, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if exists(filepath.Join(path, "wp-content", "object-cache.php")) {
		return nil, errors.New("this branch has an object cache (wp-content/object-cache.php), which the copy would share with the project")
	}
	b, err := config.ReadProjectFile(filepath.Join(parent.Path, "wp-config.php"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return readWPConfig(b, parent.Path, port)
}

// wpFinishCopy gives a worktree's database copy its address, then writes the worktree's wp-config.php.
// The config comes last: until then the worktree has no database at all, never the project's.
func (e *Engine) wpFinishCopy(c *wpConfig, parent SiteView, id, path, database string) (string, error) {
	w, err := e.site(id)
	if err != nil {
		return "", err
	}
	creds, err := e.DatabaseCredentials(database)
	if err != nil {
		return "", err
	}
	m, ok := e.mysqlSvc()
	if !ok {
		return "", errors.New("MySQL isn't available")
	}
	db, err := m.Login(creds.User, creds.Password, database) // its own login: it has no rights to the project's database
	if err != nil {
		return "", err
	}
	defer db.Close()
	if err := wpSetAddress(db, c.prefix, w.Domain); err != nil {
		return "", fmt.Errorf("couldn't set the site's address: %w", err)
	}
	left, err := wpRewriteLinks(db, database, parent.Domain, w.Domain)
	if err != nil {
		return "", fmt.Errorf("couldn't update the links: %w", err)
	}
	text, err := c.copyFor(creds, parent.Domain, w.Domain)
	if err != nil {
		return "", err
	}
	f, err := os.OpenFile(filepath.Join(path, "wp-config.php"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	_, err = f.Write(text)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	note := ". Its links now open " + w.Domain
	switch {
	case left == 1:
		note += ", except in 1 value that still names " + parent.Domain
	case left > 1:
		note += fmt.Sprintf(", except in %d values that still name %s", left, parent.Domain)
	}
	if !gitops.Ignored(path, "wp-config.php") {
		note += ". Git doesn't ignore wp-config.php here: don't commit it, it holds the copy's password"
	}
	if exists(filepath.Join(parent.Path, "wp-load.php")) && !exists(filepath.Join(path, "wp-load.php")) {
		note += ". WordPress itself isn't in this branch, so add its files before opening it"
	} else if isDir(filepath.Join(parent.Path, "wp-content", "uploads")) && !isDir(filepath.Join(path, "wp-content", "uploads")) {
		note += ". Uploaded files aren't in this branch, so images may be missing"
	}
	return note, nil
}

// wpSetAddress points siteurl and home at domain, keeping a folder such as /wp.
func wpSetAddress(db *sql.DB, prefix, domain string) error {
	for _, name := range []string{"siteurl", "home"} {
		var old string
		if err := db.QueryRow("SELECT option_value FROM `"+prefix+"options` WHERE option_name = ?", name).Scan(&old); err != nil {
			return err
		}
		u, err := url.Parse(old)
		if err != nil {
			return errors.New("the saved " + name + " isn't an address")
		}
		if _, err := db.Exec("UPDATE `"+prefix+"options` SET option_value = ? WHERE option_name = ?", "https://"+domain+u.Path, name); err != nil {
			return err
		}
	}
	return nil
}

// wpSerialized finds PHP-serialized text, also inside JSON: it stores each string's length, so changing
// the string alone would make WordPress drop the whole value.
const wpSerialized = `s:[0-9]+:[\\]*"`

// wpRewriteLinks replaces //old with //new in every text column (post guids excepted: they are ids, not
// links) and returns how many values still name old. Running it twice changes nothing more, as //old isn't
// part of //branch.old.
// shortcut: //shop.test also matches //shop.test.example, fine while projects end in a reserved name like .test
func wpRewriteLinks(db *sql.DB, database, old, new string) (left int, err error) {
	rows, err := db.Query(`SELECT c.table_name, c.column_name, c.character_maximum_length, c.character_octet_length FROM information_schema.columns c
		JOIN information_schema.tables t ON t.table_schema = c.table_schema AND t.table_name = c.table_name AND t.table_type = 'BASE TABLE'
		WHERE c.table_schema = ? AND c.data_type IN ('char','varchar','tinytext','text','mediumtext','longtext')
		AND c.column_name <> 'guid' AND c.generation_expression = ''`, database)
	if err != nil {
		return 0, err
	}
	type column struct {
		table, name  string
		chars, bytes uint64
	}
	var cols []column
	for rows.Next() {
		var c column
		if err := rows.Scan(&c.table, &c.name, &c.chars, &c.bytes); err != nil {
			rows.Close()
			return 0, err
		}
		cols = append(cols, c)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return 0, err
	}
	quote := func(s string) string { return "`" + strings.ReplaceAll(s, "`", "``") + "`" }
	for _, c := range cols {
		t, col := quote(c.table), quote(c.name)
		changed := "REPLACE(REPLACE(" + col + ", ?, ?), ?, ?)"
		subst := []any{"//" + old, "//" + new, `\/\/` + old, `\/\/` + new}
		args := slices.Concat(subst, []any{"/" + old, wpSerialized}, subst, []any{c.chars}, subst, []any{c.bytes})
		// values that wouldn't fit stay as they are; a column MySQL refuses to change is counted below too
		_, _ = db.Exec("UPDATE "+t+" SET "+col+" = "+changed+" WHERE INSTR("+col+", ?) > 0 AND NOT REGEXP_LIKE("+col+", ?) AND CHAR_LENGTH("+changed+") <= ? AND LENGTH("+changed+") <= ?", args...)
		var n int
		if err := db.QueryRow("SELECT COUNT(*) FROM "+t+" WHERE INSTR("+col+", ?) > 0", "/"+old).Scan(&n); err != nil {
			return left, err
		}
		left += n
	}
	return left, nil
}
