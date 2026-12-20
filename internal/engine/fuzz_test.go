package engine

import (
	"os"
	"path/filepath"
	"testing"
)

// Filling in a .env must work on any text, and what was set must be what is read back.
func FuzzEnvFile(f *testing.F) {
	for _, s := range []string{"", "APP_URL=", "# APP_URL=x", "export APP_URL='a'\r\n", "APP_URL", "=\n==", " APP_URL = \"x\ny", "\xff=\x00"} {
		f.Add([]byte(s))
	}
	file := filepath.Join(f.TempDir(), ".env")
	f.Fuzz(func(t *testing.T, data []byte) {
		const url = "https://shop.test"
		out := fillEnv(data, []envKV{{"APP_URL", url}}, true)
		if err := os.WriteFile(file, out, 0o600); err != nil {
			t.Fatal(err)
		}
		lines, vals, err := readEnv(file)
		if err == nil && vals["APP_URL"] != url {
			t.Fatalf("%q became %q, read back as %q (%d lines)", data, out, vals["APP_URL"], len(lines))
		}
		_ = withAppURL(string(data), url)
	})
}
