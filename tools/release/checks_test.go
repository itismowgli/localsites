package main

import (
	"slices"
	"testing"
)

func TestNotPassed(t *testing.T) {
	runs := []ghRun{
		{"Windows", "completed", "failure"}, // newest first: the rerun's failure counts
		{"Windows", "completed", "success"},
		{"CI", "in_progress", ""},
		{"Known security holes", "completed", "success"},
	}
	if got := notPassed(runs); !slices.Equal(got, []string{"CI in_progress", "Windows failure"}) {
		t.Fatalf("%v", got)
	}
	if got := notPassed(runs[3:]); !slices.Equal(got, []string{"CI not run", "Windows not run"}) {
		t.Fatalf("%v", got)
	}
	all := []ghRun{{"CI", "completed", "success"}, {"Windows", "completed", "success"}, {"Known security holes", "completed", "success"}}
	if got := notPassed(all); got != nil {
		t.Fatalf("%v", got)
	}
}
