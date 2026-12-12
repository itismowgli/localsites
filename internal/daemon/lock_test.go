package daemon

import "testing"

// A second service on the same data folder must refuse to start, even when the first one's socket is gone.
func TestLockDataAllowsOneService(t *testing.T) {
	dir := t.TempDir()
	first, err := lockData(dir)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := lockData(dir); err == nil {
		second.Close()
		t.Fatal("second lock on the same data folder succeeded")
	}
	first.Close() // the service stopped: the next one may start
	again, err := lockData(dir)
	if err != nil {
		t.Fatalf("lock after the first was released: %v", err)
	}
	again.Close()
}
