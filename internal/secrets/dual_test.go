package secrets

import (
	"errors"
	"strings"
	"testing"
)

// fakeKC stands in for one keychain: the native store or the old `security` one.
type fakeKC struct {
	m                      map[string]string
	getErr, setErr, delErr error
	afterGet               func() // runs once the value was read: lets a test race another writer
	rawAdd                 func(key, value string) error
}

func newFake() *fakeKC { return &fakeKC{m: map[string]string{}} }

func (f *fakeKC) Get(k string) (string, error) {
	if f.getErr != nil {
		return "", f.getErr
	}
	v, ok := f.m[k]
	if !ok {
		return "", ErrNotFound
	}
	if f.afterGet != nil {
		defer f.afterGet()
	}
	return v, nil
}
func (f *fakeKC) Set(k, v string) error {
	if f.setErr != nil {
		return f.setErr
	}
	f.m[k] = v
	return nil
}
func (f *fakeKC) Add(k, v string) error {
	if f.setErr != nil {
		return f.setErr
	}
	if _, ok := f.m[k]; ok {
		return ErrExists
	}
	if f.rawAdd != nil {
		return f.rawAdd(k, v)
	}
	f.m[k] = v
	return nil
}
func (f *fakeKC) Delete(k string) error {
	if f.delErr != nil {
		return f.delErr
	}
	delete(f.m, k)
	return nil
}

func (f *fakeKC) Names() ([]string, error) {
	var out []string
	for k := range f.m {
		out = append(out, k)
	}
	return out, nil
}

func newDual(trusted bool) (*dualStore, *fakeKC, *fakeKC) {
	n, o := newFake(), newFake()
	return &dualStore{native: n, old: o, trusted: trusted, lock: func() (func(), error) { return func() {}, nil }}, n, o
}

func TestMovesOldItemThenDropsIt(t *testing.T) {
	d, n, o := newDual(true)
	o.m["db-a"] = "pw"
	if v, err := d.Get("db-a"); err != nil || v != "pw" {
		t.Fatalf("get = %q %v", v, err)
	}
	if n.m["db-a"] != "pw" {
		t.Fatal("not saved natively")
	}
	if _, ok := o.m["db-a"]; ok {
		t.Fatal("old item kept after a verified move")
	}
}

func TestMoveFailuresKeepTheOldItemWorking(t *testing.T) {
	cases := map[string]func(n, o *fakeKC){
		"write fails":     func(n, o *fakeKC) { n.setErr = errors.New("denied") },
		"read-back wrong": func(n, o *fakeKC) { n.rawAdd = func(k, v string) error { n.m[k] = "other"; return nil } },
		"delete fails":    func(n, o *fakeKC) { o.delErr = errors.New("busy") },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			d, n, o := newDual(true)
			o.m["db-a"] = "pw"
			setup(n, o)
			if v, err := d.Get("db-a"); err != nil || v != "pw" {
				t.Fatalf("get = %q %v (the old value must still be served)", v, err)
			}
			if o.m["db-a"] != "pw" {
				t.Fatal("old item lost")
			}
			// retried next time, once the problem is gone
			n.setErr, o.delErr, n.rawAdd = nil, nil, nil
			if v, _ := d.Get("db-a"); v != "pw" || n.m["db-a"] != "pw" {
				t.Fatal("move not retried")
			}
			if _, ok := o.m["db-a"]; ok {
				t.Fatal("old item kept after the retry")
			}
		})
	}
}

func TestNotFoundOnlyWhenReallyMissing(t *testing.T) {
	d, n, o := newDual(true)
	if _, err := d.Get("x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing = %v", err)
	}
	refused := errors.New("keychain: refused (status -25293)")
	n.getErr = refused
	o.m["x"] = "pw"
	if _, err := d.Get("x"); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("refused native read must not look missing: %v", err)
	}
	n.getErr, o.getErr = nil, refused
	if _, err := d.Get("y"); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("refused old read must not look missing: %v", err)
	}
}

func TestOtherWriterWinsAMoveRace(t *testing.T) {
	d, n, o := newDual(true)
	o.m["k"] = "old"
	// another process saves a new value after we read the old one, before our add
	o.afterGet = func() { n.m["k"] = "newer"; delete(o.m, "k") }
	v, err := d.Get("k")
	if err != nil || v != "newer" || n.m["k"] != "newer" {
		t.Fatalf("get = %q %v native=%q", v, err, n.m["k"])
	}
}

func TestSetAndDeleteHandleBothNames(t *testing.T) {
	d, n, o := newDual(true)
	o.m["k"] = "stale"
	if err := d.Set("k", "fresh"); err != nil {
		t.Fatal(err)
	}
	if _, ok := o.m["k"]; ok || n.m["k"] != "fresh" {
		t.Fatalf("set left old=%v native=%q", o.m, n.m["k"])
	}
	o.m["k"] = "stale"
	o.delErr = errors.New("busy")
	if err := d.Delete("k"); err == nil {
		t.Fatal("a failed old delete must be reported")
	}
	if n.m["k"] != "fresh" {
		t.Fatal("native removed although the old one stayed: the stale value would come back")
	}
	o.delErr = nil
	if err := d.Delete("k"); err != nil {
		t.Fatal(err)
	}
	if len(n.m)+len(o.m) != 0 {
		t.Fatal("not deleted everywhere")
	}
	// Set that cannot write natively must not touch the old item
	o.m["k"] = "keep"
	n.setErr = errors.New("denied")
	if d.Set("k", "v") == nil || o.m["k"] != "keep" {
		t.Fatal("old item touched by a failed set")
	}
}

func TestItemsOutsideLocalSitesNamesUntouched(t *testing.T) {
	d, n, o := newDual(true)
	o.m["x"] = "1" // stands for items the release tool keeps under its own names
	_ = d.Set("db-a", "pw")
	_ = d.Delete("db-a")
	if o.m["x"] != "1" || len(n.m) != 0 {
		t.Fatal("unrelated item changed")
	}
}

func TestDevelopmentBuildReportsItemsItIsNotTrustedFor(t *testing.T) {
	d, n, o := newDual(false)
	o.m["a"] = "old"
	if v, err := d.Get("a"); err != nil || v != "old" {
		t.Fatalf("dev get = %q %v", v, err)
	}
	if _, ok := o.m["a"]; !ok || len(n.m) != 0 {
		t.Fatal("a development build must not move items")
	}
	if _, err := d.Get("missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing = %v", err)
	}
	n.getErr = errors.New("keychain: refused (status -25293)")
	_, err := d.Get("signed-only")
	if err == nil || errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "signed") {
		t.Fatalf("want a clear error, got %v", err)
	}
	if d.Set("signed-only", "v") == nil || d.Delete("signed-only") == nil {
		t.Fatal("a dev build must not shadow an item owned by a signed build")
	}
}

func TestValidation(t *testing.T) {
	d, _, _ := newDual(true)
	if d.Set("bad key!", "v") == nil || d.Set("k", "") == nil || d.Set("k", "a\x00b") == nil {
		t.Fatal("invalid input accepted")
	}
	if _, err := d.Get("bad key!"); err == nil {
		t.Fatal("invalid key accepted")
	}
	if err := d.Set("k", "line1\nline2 \"q\" "+strings.Repeat("x", 5000)); err != nil {
		t.Fatalf("native store should take newlines and long values: %v", err)
	}
}

func TestGetOrCreateOnlyCreatesWhenMissing(t *testing.T) {
	f := newFake()
	gen := func() string { return "generated" }
	if v, err := GetOrCreate(f, "k", gen); err != nil || v != "generated" || f.m["k"] != "generated" {
		t.Fatalf("missing: %q %v", v, err)
	}
	f.m["k"] = "kept"
	if v, _ := GetOrCreate(f, "k", gen); v != "kept" {
		t.Fatal("existing value replaced")
	}
	f.getErr = errors.New("keychain: refused")
	if _, err := GetOrCreate(f, "k", gen); err == nil || f.m["k"] != "kept" {
		t.Fatalf("a refused read must be an error and leave the value alone: %v %q", err, f.m["k"])
	}
}

// Going back to 1.8.x: it only knows the old items, so every password must be there before it starts.
func TestMoveBackForAnOlderVersion(t *testing.T) {
	d, n, o := newDual(true)
	n.m["a"], n.m["b"] = "1", "2"
	if err := MoveBack(d); err != nil {
		t.Fatal(err)
	}
	if o.m["a"] != "1" || o.m["b"] != "2" || len(n.m) != 0 {
		t.Fatalf("old=%v native=%v", o.m, n.m)
	}
	// the service still runs for a moment: reading or saving must not move them forward again
	if v, err := d.Get("a"); err != nil || v != "1" || len(n.m) != 0 {
		t.Fatalf("get after = %q %v native=%v", v, err, n.m)
	}
	if err := d.Set("b", "3"); err != nil || o.m["b"] != "3" || len(n.m) != 0 {
		t.Fatalf("set after = %v old=%v native=%v", err, o.m, n.m)
	}
}

func TestMoveBackFailureChangesNothing(t *testing.T) {
	d, n, o := newDual(true)
	n.m["a"], n.m["b"] = "1", "2"
	o.setErr = errors.New("denied")
	if MoveBack(d) == nil {
		t.Fatal("failure not reported")
	}
	if n.m["a"] != "1" || n.m["b"] != "2" || len(o.m) != 0 {
		t.Fatalf("old=%v native=%v", o.m, n.m)
	}
	if v, err := d.Get("a"); err != nil || v != "1" {
		t.Fatalf("get = %q %v", v, err)
	}
}
