package paths

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// A folder that others could read, made before LocalSites protected it, is closed with everything in it.
func TestEnsureClosesAnOpenFolder(t *testing.T) {
	data := filepath.Join(t.TempDir(), "ls")
	if err := os.MkdirAll(filepath.Join(data, "config"), 0o700); err != nil {
		t.Fatal(err)
	}
	sd, err := windows.SecurityDescriptorFromString("D:(A;OICI;FA;;;WD)") // everyone
	if err != nil {
		t.Fatal(err)
	}
	acl, _, _ := sd.DACL()
	if err := windows.SetNamedSecurityInfo(data, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(data, "config", "key")
	if err := os.WriteFile(key, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	access := func(f string) string {
		sd, err := windows.GetNamedSecurityInfo(f, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
		if err != nil {
			t.Fatal(err)
		}
		return sd.String()
	}
	if !strings.Contains(access(key), ";;;WD)") {
		t.Fatalf("the test's own set-up didn't work: %s", access(key))
	}
	t.Setenv("LOCALSITES_HOME", data)
	for range 2 { // the second time it is already closed
		if err := Default().Ensure(); err != nil {
			t.Fatal(err)
		}
		for _, f := range []string{data, key} {
			if a := access(f); strings.Contains(a, ";;;WD)") || strings.Contains(a, ";;;BU)") || strings.Contains(a, ";;;AU)") {
				t.Errorf("%s is still open to others: %s", f, a)
			}
		}
	}
	if _, err := os.ReadFile(key); err != nil {
		t.Errorf("the owner can't read it any more: %v", err)
	}
}
