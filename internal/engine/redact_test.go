package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRedactLog(t *testing.T) {
	dir := t.TempDir()
	env := "# c\nAPP_NAME=Shop\nexport STRIPE_SECRET=\"sk_test_FAKE1234567890\"\nDB_PASSWORD=abc12\n"
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	vals := secretValues([]map[string]string{{"API_TOKEN": "FAKE_TOKEN_abcdefgh"}}, []string{dir, filepath.Join(dir, "none")})
	log := "key sk_test_FAKE1234567890 tok FAKE_TOKEN_abcdefgh name Shop pw abc12"
	got := redactWith(vals, log)
	want := "key [secret STRIPE_SECRET] tok [secret API_TOKEN] name Shop pw abc12"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestRedactLongestFirst(t *testing.T) {
	vals := map[string]string{"secretvalue": "SHORT_ONE", "secretvalue-extended": "LONG_ONE"}
	got := redactWith(vals, "x secretvalue-extended y secretvalue")
	if got != "x [secret LONG_ONE] y [secret SHORT_ONE]" || strings.Contains(got, "extended") {
		t.Fatalf("got %q", got)
	}
}
