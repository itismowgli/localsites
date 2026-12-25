package secrets

import "testing"

func TestPlainFileOnlyInASandbox(t *testing.T) {
	t.Setenv("LOCALSITES_SECRETS", "file")
	t.Setenv("LOCALSITES_HOME", "")
	if _, plain := New(t.TempDir()).(*fileStore); plain {
		t.Error("a variable alone switched the person's passwords to a plain file")
	}
	t.Setenv("LOCALSITES_HOME", t.TempDir())
	if _, plain := New(t.TempDir()).(*fileStore); !plain {
		t.Error("a sandbox must use the file")
	}
}
