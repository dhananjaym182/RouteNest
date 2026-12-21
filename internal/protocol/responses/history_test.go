package responses

import (
	"strings"
	"testing"
)

func TestToolHistoryRetainsParallelCallsAndMultipartResults(t *testing.T) {
	large := strings.Repeat("long tool result\n", 20000) + "end"
	input := []any{
		map[string]any{"role": "user", "content": "run both"},
		map[string]any{"type": "reasoning", "summary": []any{map[string]any{"text": "summary"}}},
		map[string]any{"type": "function_call", "call_id": "a", "name": "first", "arguments": "{}"},
		map[string]any{"type": "function_call", "call_id": "b", "name": "second", "arguments": "{}"},
		map[string]any{"type": "function_call_output", "call_id": "a", "output": []any{map[string]any{"type": "input_text", "text": "start"}, map[string]any{"type": "input_text", "text": large}}},
		map[string]any{"type": "function_call_output", "call_id": "b", "output": "other"},
	}
	msgs, err := InputToMessages(input)
	if err != nil || len(msgs) != 4 {
		t.Fatalf("got %d messages: %v", len(msgs), err)
	}
	if msgs[0].(map[string]any)["content"] != "run both" {
		t.Error("lost shorthand user message")
	}
	assistant := msgs[1].(map[string]any)
	calls, _ := assistant["tool_calls"].([]any)
	if len(calls) != 2 || assistant["reasoning_content"] != "summary" {
		t.Error("lost parallel calls or their reasoning summary")
	}
	if msgs[2].(map[string]any)["content"] != "start\n"+large || msgs[3].(map[string]any)["content"] != "other" {
		t.Error("lost tool result data")
	}
}
