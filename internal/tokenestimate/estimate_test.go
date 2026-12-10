package tokenestimate

import (
	"strings"
	"testing"
)

func TestRequestIsConservative(t *testing.T) {
	base := map[string]any{
		"messages": []any{map[string]any{"role": "user", "content": strings.Repeat("a", 300)}},
	}
	if got := Request(base); got < 100 {
		t.Fatalf("300 ASCII chars estimated at %d tokens, want >= 100", got)
	}
	toolSchema := map[string]any{
		"name":        "edit_file",
		"description": "edit a file on disk",
		"parameters":  map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}}},
	}
	withTools := map[string]any{
		"messages": base["messages"],
		"tools":    []any{map[string]any{"type": "function", "function": toolSchema}},
	}
	if Request(withTools) <= Request(base) {
		t.Fatal("tool schemas must contribute to the input token estimate")
	}
	cjk := map[string]any{
		"messages": []any{map[string]any{"role": "user", "content": strings.Repeat("中", 300)}},
	}
	if got := Request(cjk); got < 250 {
		t.Fatalf("300 CJK chars estimated at %d tokens, want >= 250", got)
	}
}
