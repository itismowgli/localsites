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
		{"Linux package", "completed", "failure"},
	}
	if got := notPassed(runs); !slices.Equal(got, []string{"CI in_progress", "Windows failure", "Linux package failure"}) {
		t.Fatalf("%v", got)
	}
	if got := notPassed(runs[3:4]); !slices.Equal(got, []string{"CI not run", "Windows not run", "Linux package not run"}) {
		t.Fatalf("%v", got)
	}
	all := []ghRun{{"CI", "completed", "success"}, {"Windows", "completed", "success"}, {"Known security holes", "completed", "success"}, {"Linux package", "completed", "success"}}
	if got := notPassed(all); got != nil {
		t.Fatalf("%v", got)
	}
}

// Only a check that never started is started by the tool: a failed or running one is for a person to look at.
func TestNotRun(t *testing.T) {
	runs := []ghRun{{"CI", "completed", "failure"}, {"Windows", "queued", ""}, {"Website", "completed", "success"}}
	if got := notRun(runs); !slices.Equal(got, []string{"Known security holes", "Linux package"}) {
		t.Fatalf("%v", got)
	}
}
