package ipc

import (
	"slices"
	"testing"
)

// The dashboard's list holds the tools an agent sees, those that read the store
// included.
func TestListToolsHoldsTheStoreTools(t *testing.T) {
	var names []string
	for _, tool := range ListTools("demo", func(string) bool { return true }) {
		names = append(names, tool.Name)
	}
	for _, want := range []string{"reply", "inspect_messages", "find_messages", "fetch_history", "get_thread"} {
		if !slices.Contains(names, want) {
			t.Errorf("%s is missing from %v", want, names)
		}
	}
}
