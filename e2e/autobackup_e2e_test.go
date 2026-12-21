//go:build e2e

package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/localsites/localsites/internal/api"
	"github.com/localsites/localsites/internal/dbclient"
	"github.com/localsites/localsites/internal/engine"
)

// Row edits and queries that change data get a backup first, which brings the old data back.
func TestAutomaticBackups(t *testing.T) {
	ev := setup(t)
	e := ev.e
	read := func(conn, schema, q string) string {
		t.Helper()
		r, err := e.Data.Query(conn, dbclient.QueryRequest{Schema: schema, SQL: q})
		if err != nil {
			t.Fatal(err)
		}
		var s []string
		for _, row := range r.Rows {
			s = append(s, *row[0])
		}
		return strings.Join(s, ",")
	}
	str := func(s string) *string { return &s }
	edit := func(schema, title string) dbclient.Changes {
		return dbclient.Changes{Schema: schema, Table: "posts", Updates: []dbclient.RowUpdate{{Key: map[string]*string{"id": str("1")}, Set: map[string]*string{"title": &title}}}}
	}
	// the same story on both servers
	story := func(conn, db, schema, kind string, backups func(string) ([]engine.BackupFile, error), restore func(string, string) ([]string, error)) {
		if err := e.Data.SetReadOnly(conn, false); err != nil {
			t.Fatal(err)
		}
		run := func(q string) engine.DataResult {
			t.Helper()
			r, err := e.RunQuery(conn, dbclient.QueryRequest{Schema: schema, SQL: q, AllowWrite: true}, false)
			if err != nil {
				t.Fatalf("%s: %v", q, err)
			}
			return r
		}
		count := func() int {
			t.Helper()
			l, err := backups(db)
			if err != nil {
				t.Fatal(err)
			}
			return len(l)
		}
		run("CREATE TABLE posts (id int PRIMARY KEY, title varchar(50))")
		run("INSERT INTO posts VALUES (1, 'old'), (2, 'two')")
		n := count()
		if n != 1 {
			t.Fatalf("%s: %d backups after two changes in a row", kind, n)
		}
		if r := run("SELECT title FROM posts"); len(r.Backups) != 0 || count() != n {
			t.Fatalf("%s: reading made a backup", kind)
		}
		first := run("UPDATE posts SET title = 'all'") // no WHERE: a backup of its own
		if count() != n+1 || len(first.Backups) != 1 || first.Backups[0].Database != db || first.Backups[0].Kind != kind {
			t.Fatalf("%s: %+v, %d backups", kind, first.Backups, count())
		}
		saved, err := e.SaveRows(conn, edit(schema, "edited"), false)
		if err != nil || saved.Updated != 1 || len(saved.Backups) != 1 || saved.Backups[0].File != first.Backups[0].File {
			t.Fatalf("%s: a row edit right after: %+v %v", kind, saved, err)
		}
		// a change that can't be saved makes no backup
		if _, err := e.SaveRows(conn, dbclient.Changes{Schema: schema, Table: "nope", Updates: edit(schema, "x").Updates}, false); err == nil {
			t.Fatal("saved to a table that isn't there")
		}
		if _, err := restore(db, first.Backups[0].File); err != nil {
			t.Fatal(err)
		}
		if got := read(conn, schema, "SELECT title FROM posts ORDER BY id"); got != "old,two" {
			t.Fatalf("%s: restored %q", kind, got)
		}
		// after a restore the next edit has a backup of its own
		n = count()
		if _, err := e.SaveRows(conn, edit(schema, "again"), false); err != nil || count() != n+1 {
			t.Fatalf("%s: edit after a restore: %v, %d backups", kind, err, count())
		}
		// a damaged backup is refused
		if _, err := restore(db, "/etc/hosts"); err == nil {
			t.Fatal("restored a file that isn't a backup")
		}
	}
	for _, d := range []string{"shop", "other"} {
		if _, err := e.CreateDatabase(d); err != nil {
			t.Fatal(err)
		}
	}
	story("localsites", "shop", "shop", "mysql", e.Backups, e.RestoreBackup)

	// a query that names another database backs that one up as well
	r, err := e.RunQuery("localsites", dbclient.QueryRequest{Schema: "shop", SQL: "CREATE TABLE other.t (id int)", AllowWrite: true}, false)
	if err != nil || len(r.Backups) != 2 || r.Backups[0].Database != "other" {
		t.Fatalf("another database: %+v %v", r.Backups, err)
	}

	// a procedure can write anywhere: every database is backed up
	if _, err := e.RunQuery("localsites", dbclient.QueryRequest{Schema: "shop", SQL: "CREATE PROCEDURE tidy() INSERT INTO other.t VALUES (1)", AllowWrite: true}, false); err != nil {
		t.Fatal(err)
	}
	if r, err := e.RunQuery("localsites", dbclient.QueryRequest{Schema: "shop", SQL: "CALL tidy()", AllowWrite: true}, false); err != nil || len(r.Backups) != 2 {
		t.Fatalf("a procedure: %+v %v", r.Backups, err)
	}
	// a system database can't be backed up, so it isn't changed unasked
	if _, err := e.RunQuery("localsites", dbclient.QueryRequest{Schema: "mysql", SQL: "CREATE TABLE zz (id int)", AllowWrite: true}, false); err == nil || !strings.Contains(err.Error(), "Nothing was changed") {
		t.Fatalf("a system database: %v", err)
	}

	// no backup, no change; the person can go on without one, agents can't
	if err := os.Rename(e.P.Backups, e.P.Backups+"-away"); err != nil {
		t.Fatal(err)
	}
	write(t, e.P.Backups, "a file in the way")
	drop := dbclient.QueryRequest{Schema: "shop", SQL: "DROP TABLE posts", AllowWrite: true}
	if _, err := e.RunQuery("localsites", drop, false); err == nil || !strings.Contains(err.Error(), "Nothing was changed") {
		t.Fatalf("without a backup: %v", err)
	}
	if got := read("localsites", "shop", "SELECT count(*) FROM posts"); got != "2" {
		t.Fatalf("the table has %s rows", got)
	}
	srv := &api.Server{E: e, Identify: api.NoGate}
	if err := srv.Listen(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	c, err := api.Dial(e.P)
	if err != nil {
		t.Fatal(err)
	}
	for _, who := range []string{"mcp", "cli-script"} {
		if _, err := c.As(who).Call("data.query", map[string]any{"id": "localsites", "schema": "shop", "sql": "DROP TABLE posts", "allow_write": true, "no_backup": true}); err == nil || !strings.Contains(err.Error(), "only the person") {
			t.Fatalf("%s without a backup: %v", who, err)
		}
	}
	if _, err := e.RunQuery("localsites", drop, true); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(e.P.Backups)
	if err := os.Rename(e.P.Backups+"-away", e.P.Backups); err != nil {
		t.Fatal(err)
	}

	// a backup that can't be read changes nothing
	unreadable := filepath.Join(e.P.Backups, "other-20250101-000000.sql.gz")
	write(t, unreadable, "not gzip")
	if _, err := e.RestoreBackup("other", unreadable); err == nil {
		t.Fatal("restored rubbish")
	}
	if got := read("localsites", "other", "SELECT count(*) FROM information_schema.tables WHERE table_schema = 'other'"); got != "1" {
		t.Fatalf("a bad backup emptied the database: %s tables", got)
	}
	_ = os.Remove(unreadable)

	// clean-up: the newest 20 automatic ones for up to 7 days; what the person made stays
	mine, err := e.Backup("shop")
	if err != nil {
		t.Fatal(err)
	}
	ago := time.Now().AddDate(0, 0, -30)
	_ = os.Chtimes(mine, ago, ago)
	auto, _ := e.Backups("shop")
	for _, b := range auto {
		if b.Note == "before editing rows" {
			_ = os.Chtimes(b.File, ago, ago)
		}
	}
	for i := 0; i < 25; i++ {
		f := filepath.Join(e.P.Backups, fmt.Sprintf("other-20260101-0000%02d.sql.gz", i))
		write(t, f, "x")
		write(t, f+".note", "before a query that can change data")
	}
	e.CleanAutoBackups()
	if all, _ := filepath.Glob(filepath.Join(e.P.Backups, "other-20260101-*.sql.gz")); len(all) != 25 {
		t.Fatalf("a burst of changes pushed out backups from today: %d of 25 left", len(all))
	}
	for i := 0; i < 25; i++ {
		two := time.Now().AddDate(0, 0, -2)
		_ = os.Chtimes(filepath.Join(e.P.Backups, fmt.Sprintf("other-20260101-0000%02d.sql.gz", i)), two, two)
	}
	e.CleanAutoBackups()
	left, _ := filepath.Glob(filepath.Join(e.P.Backups, "other-*.sql.gz"))
	if len(left) != 20 || strings.Contains(strings.Join(left, " "), "other-20260101-000000.") {
		t.Fatalf("%d left: %v", len(left), left)
	}
	if _, err := os.Stat(mine); err != nil {
		t.Fatal("a backup the person made is gone")
	}
	auto, _ = e.Backups("shop")
	for _, b := range auto {
		if b.Note == "before editing rows" {
			t.Fatal("an old automatic backup stayed")
		}
	}

	if _, err := os.Stat(brewPath("opt/postgresql@17/bin/postgres")); err != nil {
		t.Skip("PostgreSQL not installed")
	}
	yes, port := true, freePort(t)
	if err := e.SetAddon("postgres", engine.AddonPatch{Enabled: &yes, Port: &port}); err != nil {
		t.Fatal(err)
	}
	e.Apply()
	if _, err := e.PGCreate("shop_pg"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.PGDatabases(); err != nil {
		t.Fatal(err)
	}
	story(engine.PGConnID("shop_pg"), "shop_pg", "public", "pg", e.PGBackups, e.PGRestore)
	// a backup that can't be loaded changes nothing
	bad := filepath.Join(e.P.Backups, "pg-shop_pg-20260101-000000.sql.gz")
	write(t, bad, "not gzip")
	if _, err := e.PGRestore("shop_pg", bad); err == nil {
		t.Fatal("restored rubbish")
	}
	if got := read(engine.PGConnID("shop_pg"), "public", "SELECT title FROM posts ORDER BY id"); got != "again,two" {
		t.Fatalf("after a bad restore: %q", got)
	}
	list, _ := e.PGDatabases()
	if len(list) != 1 {
		t.Fatalf("databases left behind: %+v", list)
	}
}
