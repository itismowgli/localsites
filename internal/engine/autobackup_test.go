package engine

import (
	"strings"
	"testing"

	"github.com/localsites/localsites/internal/dbclient"
	"github.com/localsites/localsites/internal/paths"
)

func TestAutoBackupNeedsDiskSpace(t *testing.T) {
	e := &Engine{P: paths.Paths{Backups: t.TempDir()}}
	if _, err := e.autoBackup("mysql", "", "shop", noteEdit, 1e9, false); err == nil || !strings.Contains(err.Error(), "free") {
		t.Fatalf("a database larger than the disk: %v", err)
	}
}

func TestWhichQueriesGetABackup(t *testing.T) {
	for q, want := range map[string][2]bool{ // can change data, always its own backup
		"SELECT 1":                         {false, false},
		"SELECT tidy_up()":                 {true, false}, // a function can change data
		"UPDATE posts SET a='where am i'":  {true, true},
		"select * from posts where id = 2": {false, false},
		"INSERT INTO posts VALUES (1)":     {true, false},
		"UPDATE posts SET a=1 WHERE id=2":  {true, true},
		"UPDATE posts SET a=1":             {true, true},
		"delete from posts":                {true, true},
		"/* tidy */ DROP TABLE posts":      {true, true},
		"-- x\nTRUNCATE posts":             {true, true},
		"WITH x AS (SELECT 1) DELETE FROM posts WHERE id IN (SELECT * FROM x)": {true, true},
		"EXPLAIN ANALYZE DELETE FROM posts":                                    {true, true},
		"CALL tidy()":                                                          {true, false},
	} {
		if got := [2]bool{dbclient.CanChangeData(q), bigChange(q)}; got != want {
			t.Errorf("%q: %v, want %v", q, got, want)
		}
	}
}
