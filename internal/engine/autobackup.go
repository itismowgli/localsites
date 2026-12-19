package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/localsites/localsites/internal/dbclient"
	"github.com/localsites/localsites/internal/platform"
)

// Backups made by themselves before rows are edited or a query changes data in the data browser. Only for
// databases on LocalSites' own MySQL and PostgreSQL: other servers aren't ours to copy.

const (
	autoBackupWindow = 10 * time.Minute // one backup covers the edits that follow it
	autoBackupKeep   = 20               // for each database, not counting the last day's: a burst of changes must not push out the good one
	autoBackupDays   = 7
	autoBackupSpare  = 512 << 20 // disk space that must stay free

	noteEdit  = "before editing rows" // the notes also tell automatic backups from the others when they are cleaned up
	noteQuery = "before a query that can change data"
)

// DataBackup is the backup made before a change.
type DataBackup struct {
	Kind     string    `json:"kind"` // mysql | pg
	Database string    `json:"database"`
	File     string    `json:"file"`
	Time     time.Time `json:"time"`
}

// DataSaved and DataResult are the data browser's answers, with the backups that can undo them.
type DataSaved struct {
	dbclient.SaveResult
	Backups []DataBackup `json:"backups,omitempty"`
}
type DataResult struct {
	dbclient.Result
	Backups []DataBackup `json:"backups,omitempty"`
}

// BackupFailed means the change wasn't made because the backup before it failed.
type BackupFailed struct{ Err error }

func (b BackupFailed) Error() string {
	return "Nothing was changed, because the backup before it failed: " + b.Err.Error()
}

// SaveRows saves row edits, after a backup unless the person chose to go without.
func (e *Engine) SaveRows(conn string, ch dbclient.Changes, noBackup bool) (DataSaved, error) {
	var out DataSaved
	var err error
	if !noBackup {
		if _, err = e.Data.Preview(conn, ch); err != nil { // edits that can't be saved need no backup
			return out, err
		}
		if out.Backups, err = e.backupBefore(conn, ch.Schema, "", noteEdit); err != nil {
			return out, err
		}
	}
	out.SaveResult, err = e.Data.SaveChanges(conn, ch)
	return out, err
}

// RunQuery runs one statement; one that can change data gets a backup first, unless the person chose to go without.
func (e *Engine) RunQuery(conn string, r dbclient.QueryRequest, noBackup bool) (DataResult, error) {
	var out DataResult
	var err error
	if r.AllowWrite && !noBackup && dbclient.CanChangeData(r.SQL) {
		if out.Backups, err = e.backupBefore(conn, r.Schema, r.SQL, noteQuery); err != nil {
			return out, err
		}
	}
	out.Result, err = e.Data.Query(conn, r)
	return out, err
}

var (
	bigChangeRe = regexp.MustCompile(`(?i)\b(drop|truncate|alter|rename|delete|update|replace)\b`)
	callRe      = regexp.MustCompile(`(?i)\bcall\b`)
)

// bigChange: a statement that can remove or overwrite many rows always gets a backup of its own. Whether a
// WHERE limits it isn't looked at: that word can be in a text. A match in a text only costs an extra backup.
func bigChange(sql string) bool { return bigChangeRe.MatchString(sql) }

func (e *Engine) backupBefore(conn, schema, sql, note string) ([]DataBackup, error) {
	c, err := e.Data.Get(conn)
	if err != nil || c.ReadOnly { // a change on a read-only connection is refused anyway, with its own message
		return nil, err
	}
	size := map[string]float64{} // MB, by database
	kind, prefix := "", ""
	switch {
	case conn == "localsites":
		kind = "mysql"
		list, err := e.Databases()
		if err != nil {
			return nil, BackupFailed{err}
		}
		for _, d := range list {
			size[d.Name] = d.SizeMB
		}
	case strings.HasPrefix(conn, "localsites-pg-"):
		kind, prefix, schema = "pg", "pg-", c.Database
		list, err := e.PGDatabases()
		if err != nil {
			return nil, BackupFailed{err}
		}
		for _, d := range list {
			size[d.Name] = d.SizeMB
		}
	default:
		return nil, nil
	}
	if _, ok := size[schema]; !ok && schema != "" {
		return nil, BackupFailed{fmt.Errorf("LocalSites doesn't make backups of the database %s", schema)}
	}
	var out []DataBackup
	for name, mb := range size {
		// a MySQL statement can also name another database, and a procedure can write to any
		if name != schema && !(kind == "mysql" && callRe.MatchString(sql)) && (kind != "mysql" || !regexp.MustCompile(`(?i)(^|[^\w$])`+regexp.QuoteMeta(name)+`($|[^\w$])`).MatchString(sql)) {
			continue
		}
		b, err := e.autoBackup(kind, prefix, name, note, mb, bigChange(sql))
		if err != nil {
			return nil, BackupFailed{err}
		}
		out = append(out, DataBackup{Kind: kind, Database: name, File: b.file, Time: b.at})
	}
	slices.SortFunc(out, func(a, b DataBackup) int { return strings.Compare(a.Database, b.Database) })
	return out, nil
}

func (e *Engine) autoBackup(kind, prefix, name, note string, mb float64, always bool) (autoBackupDone, error) {
	e.autoMu.Lock()
	defer e.autoMu.Unlock()
	if last, ok := e.autoLast[prefix+name]; ok && !always && time.Since(last.at) < autoBackupWindow && exists(last.file) {
		return last, nil
	}
	_ = os.MkdirAll(e.P.Backups, 0o700)
	e.cleanAutoBackups()
	if free, ok := platform.FreeDisk(e.P.Backups); ok && free < int64(mb*(1<<20))+autoBackupSpare {
		return autoBackupDone{}, fmt.Errorf("the disk has only %s free. Free some space, then try again", human(free))
	}
	var f string
	var err error
	if kind == "pg" {
		f, err = e.pgBackup(name, note)
	} else {
		f, err = e.backupNote(name, note)
	}
	if err != nil {
		return autoBackupDone{}, err
	}
	if e.autoLast == nil {
		e.autoLast = map[string]autoBackupDone{}
	}
	e.autoLast[prefix+name] = autoBackupDone{f, time.Now()}
	return e.autoLast[prefix+name], nil
}

type autoBackupDone struct {
	file string
	at   time.Time
}

// forgetAutoBackup: the whole database is about to be replaced, so the next edit needs a backup of its own.
func (e *Engine) forgetAutoBackup(key string) {
	e.autoMu.Lock()
	delete(e.autoLast, key)
	e.autoMu.Unlock()
}

// CleanAutoBackups removes automatic backups that are too old or too many. Every other backup stays.
func (e *Engine) CleanAutoBackups() {
	e.autoMu.Lock()
	defer e.autoMu.Unlock()
	e.cleanAutoBackups()
}

func (e *Engine) cleanAutoBackups() {
	notes, _ := filepath.Glob(filepath.Join(e.P.Backups, "*.sql.gz.note"))
	slices.SortFunc(notes, func(a, b string) int { // the time is in the name: newest first for each database
		return strings.Compare(strings.TrimSuffix(b, ".sql.gz.note"), strings.TrimSuffix(a, ".sql.gz.note"))
	})
	seen := map[string]int{}
	for _, n := range notes {
		b, _ := os.ReadFile(n)
		if s := string(b); s != noteEdit && s != noteQuery {
			continue
		}
		f := strings.TrimSuffix(n, ".note")
		db := backupStampRe.ReplaceAllString(filepath.Base(f), "")
		st, err := os.Stat(f)
		seen[db]++
		if err != nil || seen[db] > autoBackupKeep && time.Since(st.ModTime()) > 24*time.Hour || time.Since(st.ModTime()) > autoBackupDays*24*time.Hour {
			_ = os.Remove(f)
			_ = os.Remove(n)
		}
	}
}

var backupStampRe = regexp.MustCompile(`-\d{8}-\d{6}(-\d+)?\.sql\.gz$`)
