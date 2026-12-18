package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/localsites/localsites/internal/dbclient"
	"github.com/localsites/localsites/internal/paths"
)

type noSecrets struct{}

func (noSecrets) Get(string) (string, error) { return "", os.ErrNotExist }
func (noSecrets) Set(string, string) error   { return nil }
func (noSecrets) Delete(string) error        { return nil }

func missingSQLite(t *testing.T) (*Engine, string) {
	old := sqlite3Path
	t.Cleanup(func() { sqlite3Path = old })
	sqlite3Path = filepath.Join(t.TempDir(), "no-sqlite3")
	dir := t.TempDir()
	e := &Engine{P: paths.Paths{Home: dir, Backups: filepath.Join(dir, "backups")}}
	e.Data = dbclient.New(dir, noSecrets{}, func() []dbclient.Conn { return nil })
	db := filepath.Join(dir, "app.db")
	if err := os.WriteFile(db, []byte("not really a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Data.Save(dbclient.Conn{ID: "lite", Name: "Lite", Driver: "sqlite", File: db}, nil); err != nil {
		t.Fatal(err)
	}
	return e, dir
}

func wantInstallHint(t *testing.T, err error) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "sqlite3") || !strings.Contains(strings.ToLower(err.Error()), "install") {
		t.Fatalf("want a sentence naming the sqlite3 package to install, got %v", err)
	}
}

func TestSQLiteExportWithoutSqlite3LeavesNoFile(t *testing.T) {
	e, dir := missingSQLite(t)
	out := filepath.Join(dir, "out.sql")
	_, err := e.ExportConnection("lite", "", out, "full", false)
	wantInstallHint(t, err)
	if _, serr := os.Stat(out); serr == nil {
		t.Fatal("a failed export left a file behind")
	}
}

func TestSQLiteImportWithoutSqlite3TouchesNothing(t *testing.T) {
	e, dir := missingSQLite(t)
	in := filepath.Join(dir, "in.sql")
	if err := os.WriteFile(in, []byte("select 1;"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := e.ImportConnection("lite", "", in)
	wantInstallHint(t, err)
	if _, serr := os.Stat(e.P.Backups); serr == nil {
		t.Fatal("import made a backup folder before checking for sqlite3")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "app.db")); string(b) != "not really a database" {
		t.Fatal("the database was touched")
	}
}
