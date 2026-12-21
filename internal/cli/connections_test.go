package cli

import "testing"

func TestPickConnection(t *testing.T) {
	list := []savedConnection{{ID: "path:/a/node", Name: "node"}, {ID: "path:/b/node", Name: "node"}, {ID: "path:/c/git", Name: "git"}}
	if id, err := pickConnection(list, "git"); err != nil || id != "path:/c/git" {
		t.Errorf("name: %q %v", id, err)
	}
	if id, err := pickConnection(list, "path:/b/node"); err != nil || id != "path:/b/node" {
		t.Errorf("id: %q %v", id, err)
	}
	if _, err := pickConnection(list, "node"); err == nil {
		t.Error("two programs called node were not told apart")
	}
	if _, err := pickConnection(list, "nope"); err == nil {
		t.Error("unknown name accepted")
	}
}
