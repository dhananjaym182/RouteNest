package responses

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

type sseEvent struct {
	Name string
	Data map[string]any
}

func parseSSE(t *testing.T, raw string) []sseEvent {
	t.Helper()
	var out []sseEvent
	for _, block := range strings.Split(strings.TrimSpace(raw), "\n\n") {
		if block == "" {
			continue
		}
		var ev sseEvent
		for _, line := range strings.Split(block, "\n") {
			switch {
			case strings.HasPrefix(line, "event: "):
				ev.Name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev.Data); err != nil {
					t.Fatalf("bad data %q: %v", line, err)
				}
			}
		}
		out = append(out, ev)
	}
	return out
}

func eventNames(events []sseEvent) []string {
	names := make([]string, len(events))
	for i, e := range events {
		names[i] = e.Name
	}
	return names
}

func TestSSEWriterStart(t *testing.T) {
	rec := httptest.NewRecorder()
	NewSSEWriter(rec).Start()
	names := eventNames(parseSSE(t, rec.Body.String()))
	if len(names) != 2 || names[0] != "response.created" || names[1] != "response.in_progress" {
		t.Fatalf("events = %v", names)
	}
}

func TestSSEWriterTextLifecycle(t *testing.T) {
	rec := httptest.NewRecorder()
	s := NewSSEWriter(rec)
	st := &StreamState{}
	s.EmitDelta(map[string]any{"content": "hel"}, st)
	s.EmitDelta(map[string]any{"content": "lo"}, st)
	events := parseSSE(t, rec.Body.String())
	want := []string{
		"response.output_item.added",
		"response.content_part.added",
		"response.output_text.delta",
		"response.output_text.delta",
	}
	if got := eventNames(events); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("events = %v", got)
	}
	if events[2].Data["delta"] != "hel" || events[3].Data["delta"] != "lo" {
		t.Fatalf("deltas = %v / %v", events[2].Data["delta"], events[3].Data["delta"])
	}
	if st.Text.String() != "hello" {
		t.Fatalf("text = %q", st.Text.String())
	}
}

func TestSSEWriterReasoningDelta(t *testing.T) {
	rec := httptest.NewRecorder()
	s := NewSSEWriter(rec)
	st := &StreamState{}
	s.EmitDelta(map[string]any{"reasoning_content": "think"}, st)
	s.EmitDelta(map[string]any{"reasoning_content": "ing"}, st)
	events := parseSSE(t, rec.Body.String())
	want := []string{
		"response.output_item.added",
		"response.reasoning_summary_part.added",
		"response.reasoning_summary_text.delta",
		"response.reasoning_summary_text.delta",
	}
	if got := eventNames(events); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("events = %v", got)
	}
	if events[0].Data["item"].(map[string]any)["type"] != "reasoning" {
		t.Fatalf("added item = %v", events[0].Data["item"])
	}
	if events[2].Data["delta"] != "think" || events[3].Data["delta"] != "ing" {
		t.Fatalf("deltas = %v / %v", events[2].Data["delta"], events[3].Data["delta"])
	}
	if st.Reasoning.String() != "thinking" {
		t.Fatalf("reasoning = %q", st.Reasoning.String())
	}
}

func TestSSEWriterReasoningCompleteClosesItem(t *testing.T) {
	rec := httptest.NewRecorder()
	s := NewSSEWriter(rec)
	st := &StreamState{}
	s.EmitDelta(map[string]any{"reasoning": "why"}, st)
	s.Complete(st, Usage{})
	events := parseSSE(t, rec.Body.String())
	want := []string{
		"response.output_item.added",
		"response.reasoning_summary_part.added",
		"response.reasoning_summary_text.delta",
		"response.reasoning_summary_text.done",
		"response.reasoning_summary_part.done",
		"response.output_item.done",
		"response.completed",
	}
	if got := eventNames(events); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("events = %v", got)
	}
	if events[3].Data["text"] != "why" {
		t.Fatalf("done text = %v", events[3].Data["text"])
	}
}

func TestSSEWriterToolCalls(t *testing.T) {
	rec := httptest.NewRecorder()
	s := NewSSEWriter(rec)
	st := &StreamState{}
	s.EmitDelta(map[string]any{"tool_calls": []any{
		map[string]any{"id": "call_1", "function": map[string]any{"name": "lookup", "arguments": `{"q":`}},
	}}, st)
	s.EmitDelta(map[string]any{"tool_calls": []any{
		map[string]any{"function": map[string]any{"arguments": `"x"}`}},
	}}, st)
	s.Complete(st, Usage{Prompt: 3, Completion: 4, Cached: 1, Total: 7})

	events := parseSSE(t, rec.Body.String())
	var added, argsDone, itemDone, completed map[string]any
	for _, e := range events {
		switch e.Name {
		case "response.output_item.added":
			if added == nil {
				added = e.Data
			}
		case "response.function_call_arguments.done":
			argsDone = e.Data
		case "response.output_item.done":
			itemDone = e.Data
		case "response.completed":
			completed = e.Data
		}
	}
	if added == nil || added["output_index"] != float64(0) {
		t.Fatalf("tool item not announced: %v", added)
	}
	if argsDone == nil || argsDone["arguments"] != `{"q":"x"}` {
		t.Fatalf("arguments = %v", argsDone)
	}
	item, _ := itemDone["item"].(map[string]any)
	if item["call_id"] != "call_1" || item["name"] != "lookup" {
		t.Fatalf("item = %v", item)
	}
	resp, _ := completed["response"].(map[string]any)
	usage, _ := resp["usage"].(map[string]any)
	if usage["input_tokens"] != float64(3) || usage["output_tokens"] != float64(4) {
		t.Fatalf("usage = %v", usage)
	}
}

func TestSSEWriterCompleteWithoutText(t *testing.T) {
	rec := httptest.NewRecorder()
	s := NewSSEWriter(rec)
	s.Model = "m"
	s.Complete(&StreamState{}, Usage{})

	events := parseSSE(t, rec.Body.String())
	if len(events) != 1 || events[0].Name != "response.completed" {
		t.Fatalf("events = %v", eventNames(events))
	}
	resp, _ := events[0].Data["response"].(map[string]any)
	if resp["model"] != "m" || resp["output_text"] != "" {
		t.Fatalf("response = %v", resp)
	}
}

func TestSSEWriterCompleteText(t *testing.T) {
	rec := httptest.NewRecorder()
	s := NewSSEWriter(rec)
	st := &StreamState{}
	s.EmitDelta(map[string]any{"content": "done"}, st)
	s.Complete(st, Usage{})
	events := parseSSE(t, rec.Body.String())
	names := eventNames(events)
	if names[len(names)-1] != "response.completed" {
		t.Fatalf("last event = %v", names)
	}
	for _, want := range []string{"response.output_text.done", "response.content_part.done", "response.output_item.done"} {
		found := false
		for _, n := range names {
			if n == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing %s in %v", want, names)
		}
	}
}

func TestStreamReasoningAndParallelToolsHaveDistinctItems(t *testing.T) {
	rec := httptest.NewRecorder()
	s := NewSSEWriter(rec)
	st := &StreamState{}
	s.EmitDelta(map[string]any{"reasoning_content": "summary"}, st)
	s.EmitDelta(map[string]any{"content": "answer"}, st)
	s.EmitDelta(map[string]any{"tool_calls": []any{
		map[string]any{"id": "a", "function": map[string]any{"name": "read", "arguments": "{}"}},
		map[string]any{"id": "b", "function": map[string]any{"name": "read", "arguments": "{}"}},
	}}, st)
	s.Complete(st, Usage{})
	ids := map[string]bool{}
	var completed []any
	for _, e := range parseSSE(t, rec.Body.String()) {
		if e.Name == "response.output_item.added" {
			id := e.Data["item"].(map[string]any)["id"].(string)
			if ids[id] || e.Data["output_index"] != float64(len(ids)) {
				t.Errorf("duplicate or out-of-order stream item: %v", e.Data)
			}
			ids[id] = true
		}
		if e.Name == "response.completed" {
			completed = e.Data["response"].(map[string]any)["output"].([]any)
		}
	}
	if len(completed) != 4 {
		t.Fatalf("got %d complete items", len(completed))
	}
	for i, kind := range []string{"reasoning", "message", "function_call", "function_call"} {
		item := completed[i].(map[string]any)
		if item["type"] != kind || !ids[item["id"].(string)] {
			t.Errorf("wrong completed item %v", item)
		}
	}
}

func TestSSEWriterParallelToolCalls(t *testing.T) {
	rec := httptest.NewRecorder()
	s := NewSSEWriter(rec)
	st := &StreamState{}

	// First delta: two tool calls arrive with IDs and names
	s.EmitDelta(map[string]any{"tool_calls": []any{
		map[string]any{"id": "call_1", "function": map[string]any{"name": "lookup", "arguments": `{"q":`}},
		map[string]any{"id": "call_2", "function": map[string]any{"name": "search", "arguments": `{"term":`}},
	}}, st)

	// Second delta: argument fragments for both calls (no IDs, but same array order)
	s.EmitDelta(map[string]any{"tool_calls": []any{
		map[string]any{"function": map[string]any{"arguments": `"x"}`}},
		map[string]any{"function": map[string]any{"arguments": `"y"}`}},
	}}, st)

	s.Complete(st, Usage{Prompt: 10, Completion: 20, Total: 30})

	events := parseSSE(t, rec.Body.String())

	// With no text, the calls are the first two output items.
	addedCount := 0
	argsDoneCount := 0
	itemDoneCount := 0
	var call1Args, call2Args string
	for _, e := range events {
		switch e.Name {
		case "response.output_item.added":
			if e.Data["item"].(map[string]any)["type"] == "function_call" {
				addedCount++
			}
		case "response.function_call_arguments.done":
			argsDoneCount++
			idx := e.Data["output_index"]
			if idx == float64(0) {
				call1Args = e.Data["arguments"].(string)
			} else if idx == float64(1) {
				call2Args = e.Data["arguments"].(string)
			}
		case "response.output_item.done":
			if e.Data["item"].(map[string]any)["type"] == "function_call" {
				itemDoneCount++
			}
		}
	}

	if addedCount != 2 {
		t.Fatalf("expected 2 tool call added events, got %d", addedCount)
	}
	if argsDoneCount != 2 {
		t.Fatalf("expected 2 args done events, got %d", argsDoneCount)
	}
	if itemDoneCount != 2 {
		t.Fatalf("expected 2 item done events, got %d", itemDoneCount)
	}
	if call1Args != `{"q":"x"}` {
		t.Fatalf("call 1 args = %q, want %q", call1Args, `{"q":"x"}`)
	}
	if call2Args != `{"term":"y"}` {
		t.Fatalf("call 2 args = %q, want %q", call2Args, `{"term":"y"}`)
	}
}

func TestSSEWriterInterleavedToolCalls(t *testing.T) {
	rec := httptest.NewRecorder()
	s := NewSSEWriter(rec)
	st := &StreamState{}

	// First delta: call 1 starts
	s.EmitDelta(map[string]any{"tool_calls": []any{
		map[string]any{"id": "call_1", "function": map[string]any{"name": "first", "arguments": `{"a":`}},
	}}, st)

	// Second delta: call 2 starts (parallel)
	s.EmitDelta(map[string]any{"tool_calls": []any{
		map[string]any{"function": map[string]any{"arguments": `1`}}, // fragment for call_1
		map[string]any{"id": "call_2", "function": map[string]any{"name": "second", "arguments": `{"b":`}},
	}}, st)

	// Third delta: more fragments
	s.EmitDelta(map[string]any{"tool_calls": []any{
		map[string]any{"function": map[string]any{"arguments": `2`}}, // fragment for call_1
		map[string]any{"function": map[string]any{"arguments": `3`}}, // fragment for call_2
	}}, st)

	s.Complete(st, Usage{})

	events := parseSSE(t, rec.Body.String())

	// Verify both calls completed with correct accumulated arguments
	argsDone := make(map[int]string)
	for _, e := range events {
		if e.Name == "response.function_call_arguments.done" {
			idx := int(e.Data["output_index"].(float64))
			argsDone[idx] = e.Data["arguments"].(string)
		}
	}

	if len(argsDone) != 2 {
		t.Fatalf("expected 2 tool calls, got %d", len(argsDone))
	}
	if argsDone[0] != `{"a":12` {
		t.Fatalf("call 1 args = %q, want %q", argsDone[0], `{"a":12`)
	}
	if argsDone[1] != `{"b":3` {
		t.Fatalf("call 2 args = %q, want %q", argsDone[1], `{"b":3`)
	}
}
