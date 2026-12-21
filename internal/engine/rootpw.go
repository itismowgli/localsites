package engine

import (
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/go-sql-driver/mysql"
)

const secretRootNext = "mysql-root-next"

// rootFix is the way out when the saved root password is lost: Change… then sets a new one (see resetRoot).
const rootFix = "set a new one in Settings → MySQL → Root password"

var errRootMissing = errors.New("MySQL root password is missing from the keychain; " + rootFix)

// SetRootPassword changes the LocalSites MySQL root password (a strong random one when pw is empty) and
// keeps it in the keychain. The new password is saved before MySQL is changed, so a failure halfway can
// always be recovered (see admin). When the saved password is lost or no longer works, MySQL is restarted once
// to set the new one (see resetRoot). Returns the password so the person can copy it once.
func (e *Engine) SetRootPassword(pw string) (string, error) {
	if pw == "" {
		pw = randomPassword(24)
	}
	if len(pw) < 12 {
		return "", errors.New("use at least 12 characters")
	}
	if strings.ContainsAny(pw, "'\"\\`") || strings.IndexFunc(pw, unicode.IsSpace) >= 0 || strings.IndexFunc(pw, func(r rune) bool { return r > unicode.MaxASCII }) >= 0 {
		return "", errors.New("use letters, digits and symbols other than quotes, backslashes and spaces")
	}
	if _, err := e.Secrets.Get(secretRoot); err != nil {
		return pw, e.resetRoot(pw)
	}
	db, _, _, err := e.admin()
	if err == nil {
		err = db.Ping()
	}
	if err != nil {
		if db != nil {
			db.Close()
		}
		if accessDenied(err) {
			return pw, e.resetRoot(pw)
		}
		return "", err
	}
	defer db.Close()
	if err := e.Secrets.Set(secretRootNext, pw); err != nil {
		return "", err
	}
	// ALTER USER takes no placeholders; pw was checked above to contain no quotes, backslashes or spaces
	if _, err := db.Exec("ALTER USER 'root'@'localhost' IDENTIFIED BY '" + pw + "'"); err != nil {
		_ = e.Secrets.Delete(secretRootNext)
		return "", err
	}
	if err := e.Secrets.Set(secretRoot, pw); err != nil {
		return "", err // still recoverable: the new password is under secretRootNext
	}
	_ = e.Secrets.Delete(secretRootNext)
	if m, ok := e.mysqlSvc(); ok {
		_ = os.Remove(m.InitFile()) // a first start's leftover would set the old password again on the next start
	}
	if e.Data != nil {
		e.Data.Close() // the data browser reconnects with the new password
	}
	return pw, nil
}

// resetRoot sets a root password nobody knows any more: MySQL restarts once with an init file that sets it,
// the way its first start does. Databases and project logins are untouched.
func (e *Engine) resetRoot(pw string) error {
	m, ok := e.mysqlSvc()
	if !ok {
		return errors.New("MySQL 8.4 is not installed")
	}
	if !m.Initialized() {
		return errors.New("MySQL hasn't been set up yet: it gets a root password on its first start")
	}
	e.mysqlMu.Lock()
	e.Sup.Stop(procMySQL, 30*time.Second)
	err := e.Secrets.Set(secretRoot, pw)
	if err == nil {
		// pw was checked to contain no quotes, backslashes or spaces; EnsureMySQL removes the file once MySQL answers
		err = os.WriteFile(m.InitFile(), []byte("ALTER USER 'root'@'localhost' IDENTIFIED BY '"+pw+"';\n"), 0o600)
	}
	e.mysqlMu.Unlock()
	if err != nil {
		return fmt.Errorf("couldn't save the new root password: %w", err)
	}
	_ = e.Secrets.Delete(secretRootNext)
	if e.Data != nil {
		e.Data.Close()
	}
	return e.EnsureMySQL()
}

func accessDenied(err error) bool {
	var me *mysql.MySQLError
	return errors.As(err, &me) && me.Number == 1045
}

func randomPassword(n int) string {
	const chars = "abcdefghijkmnopqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789-_.!@#%"
	b := make([]byte, n)
	for i := range b {
		k, _ := rand.Int(rand.Reader, big.NewInt(int64(len(chars))))
		b[i] = chars[k.Int64()]
	}
	return string(b)
}
