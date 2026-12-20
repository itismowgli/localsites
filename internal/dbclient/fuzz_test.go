package dbclient

import (
	"os"
	"testing"
)

// Whatever the query says: without permission to write, the database stays as it is, and a query that
// does change something must have been seen as one, because that is what makes a backup first.
func FuzzQuery(f *testing.F) {
	for _, q := range []string{"select * from users", "SELECT 1; DROP TABLE users", "select 1; pragma user_version=5", "pragma user_version=5",
		"with x as (select 1) delete from users", "/* x */ delete from users", "-- x\nselect 1", "select 1;attach 'made' as m;create table m.t(a)",
		"select 1; commit; delete from users", "explain delete from users", "values(1)", "select ';' from users", "table users", "\x00select 1", "select 'é", ";;"} {
		f.Add(q)
	}
	m, readOnlyID, file := editFixture(f)
	w, err := m.Save(Conn{Name: "Writable", Driver: "sqlite", File: file}, nil)
	if err != nil {
		f.Fatal(err)
	}
	cwd := f.TempDir()
	read := func(t *testing.T) string {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	f.Fuzz(func(t *testing.T, q string) {
		t.Chdir(cwd) // a file made by a query would land here
		before := read(t)
		for _, c := range []struct {
			id    string
			write bool
		}{{readOnlyID, false}, {w.ID, false}, {w.ID, true}} {
			if c.write && CanChangeData(q) {
				return // allowed to change data, and known to
			}
			_, _ = m.Query(c.id, QueryRequest{SQL: q, AllowWrite: c.write})
			if read(t) != before {
				t.Fatalf("%+v: %q changed the database unnoticed", c, q)
			}
			if made, _ := os.ReadDir("."); len(made) > 0 {
				t.Fatalf("%+v: %q made the file %s", c, q, made[0].Name())
			}
		}
	})
}
