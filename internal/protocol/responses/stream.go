package responses

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// SSEWriter emits a Responses event stream. It writes HTTP bytes and flushes;
// callers own request lifecycle, logging, and usage accounting.
type SSEWriter struct {
	W       http.ResponseWriter
	Flusher http.Flusher
	MsgID   string
	RespID  string
	Model   string
}

// NewSSEWriter wraps w with fresh response and message IDs.
func NewSSEWriter(w http.ResponseWriter) *SSEWriter {
	f, _ := w.(http.Flusher)
	return &SSEWriter{
		W:       w,
		Flusher: f,
		MsgID:   NewID("msg_"),
		RespID:  NewID("resp_"),
	}
}

// Event writes one SSE event and flushes.
func (s *SSEWriter) Event(event string, data any) {
	b, _ := json.Marshal(data)
	fmt.Fprintf(s.W, "event: %s\ndata: %s\n\n", event, string(b))
	if s.Flusher != nil {
		s.Flusher.Flush()
	}
}

// Start emits the response.created / response.in_progress pair.
func (s *SSEWriter) Start() {
	s.Event("response.created", map[string]any{"type": "response.created"})
	s.Event("response.in_progress", map[string]any{"type": "response.in_progress"})
}

// Fail emits a terminal error event. No response.completed follows, so the
// client sees an abnormal end instead of a silently short answer.
func (s *SSEWriter) Fail(message, code string) {
	s.Event("error", map[string]any{"type": "error", "code": code, "message": message})
}

// toolCallState holds per-call accumulation for parallel tool calls.
type toolCallState struct {
	ID        string
	Name      string
	Args      strings.Builder
	Emitted   bool
	OutputIdx int
	Index     int // array index from upstream (0-based)
}

// StreamState accumulates text and function-call output across deltas.
// Supports multiple parallel tool calls via a map keyed by call ID.
type StreamState struct {
	TextEmitted      bool
	ReasoningEmitted bool
	Reasoning        strings.Builder
	Text             strings.Builder
	ToolCalls        map[string]*toolCallState
	IndexToKey       map[int]string // maps upstream array index -> toolCalls key
	NextOutputIdx    int            // increments for each new tool call; 0 is reserved for text, so start at 1
}

// EmitDelta handles one chat.completion delta and emits the matching Responses
// events. Text, reasoning, and function-call arguments are preserved.
// Supports multiple parallel tool calls by tracking each call ID independently.
func (s *SSEWriter) EmitDelta(delta map[string]any, st *StreamState) {
	if c, ok := delta["content"].(string); ok && c != "" {
		if !st.TextEmitted {
			st.TextEmitted = true
			s.Event("response.output_item.added", map[string]any{
				"type": "response.output_item.added", "output_index": 0,
				"item": map[string]any{"id": s.MsgID, "type": "message", "role": "assistant", "status": "in_progress", "content": []any{}},
			})
			s.Event("response.content_part.added", map[string]any{
				"type": "response.content_part.added", "item_id": s.MsgID, "output_index": 0, "content_index": 0,
				"part": map[string]any{"type": "output_text", "text": "", "annotations": []any{}},
			})
		}
		st.Text.WriteString(c)
		s.Event("response.output_text.delta", map[string]any{
			"type": "response.output_text.delta", "item_id": s.MsgID, "output_index": 0, "content_index": 0, "delta": c,
		})
	}
	if r := reasoningDelta(delta); r != "" {
		if !st.ReasoningEmitted {
			st.ReasoningEmitted = true
			s.Event("response.output_item.added", map[string]any{
				"type": "response.output_item.added", "output_index": 0,
				"item": map[string]any{"id": "rs_" + s.RespID, "type": "reasoning", "status": "in_progress", "summary": []any{}},
			})
			s.Event("response.reasoning_summary_part.added", map[string]any{
				"type": "response.reasoning_summary_part.added", "item_id": "rs_" + s.RespID, "output_index": 0, "summary_index": 0,
				"part": map[string]any{"type": "summary_text", "text": ""},
			})
		}
		st.Reasoning.WriteString(r)
		s.Event("response.reasoning_summary_text.delta", map[string]any{
			"type": "response.reasoning_summary_text.delta", "item_id": "rs_" + s.RespID, "output_index": 0, "summary_index": 0, "delta": r,
		})
	}
	if tc, ok := delta["tool_calls"].([]any); ok {
		for idx, c := range tc {
			cm, ok := c.(map[string]any)
			if !ok {
				continue
			}
			var callID string
			if id, ok := cm["id"].(string); ok && id != "" {
				callID = id
			}
			var callIndex int
			if i, ok := cm["index"].(float64); ok {
				callIndex = int(i)
			} else {
				callIndex = idx // fallback to array position
			}
			var callName string
			fn, _ := cm["function"].(map[string]any)
			if fn != nil {
				if n, ok := fn["name"].(string); ok && n != "" {
					callName = n
				}
			}

			// Find or create the tool call state.
			// Priority: 1) exact ID match, 2) index match via IndexToKey, 3) create new.
			var tcs *toolCallState
			var key string
			if callID != "" {
				key = callID
				tcs = st.ToolCalls[key]
			}
			if tcs == nil {
				// Try index-based lookup for fragments without ID.
				if st.IndexToKey != nil {
					if existingKey, ok := st.IndexToKey[callIndex]; ok {
						key = existingKey
						tcs = st.ToolCalls[key]
					}
				}
			}
			if tcs == nil {
				// Create new.
				if st.ToolCalls == nil {
					st.ToolCalls = make(map[string]*toolCallState)
				}
				if st.IndexToKey == nil {
					st.IndexToKey = make(map[int]string)
				}
				if st.NextOutputIdx == 0 {
					st.NextOutputIdx = 1 // 0 is reserved for text output
				}
				key = callID
				if key == "" {
					key = fmt.Sprintf("idx:%d", callIndex)
				}
				tcs = &toolCallState{
					ID:        callID,
					OutputIdx: st.NextOutputIdx,
					Index:     callIndex,
				}
				st.ToolCalls[key] = tcs
				st.IndexToKey[callIndex] = key
				st.NextOutputIdx++
			}
			// Ensure index mapping exists.
			if st.IndexToKey != nil {
				st.IndexToKey[callIndex] = key
			}
			if callID != "" {
				tcs.ID = callID
			}
			tcs.Index = callIndex
			if callName != "" {
				tcs.Name = callName
			}
			if fn != nil {
				if a, ok := fn["arguments"].(string); ok && a != "" {
					tcs.Args.WriteString(a)
				}
			}
			if !tcs.Emitted && tcs.Name != "" {
				tcs.Emitted = true
				s.Event("response.output_item.added", map[string]any{
					"type": "response.output_item.added", "output_index": tcs.OutputIdx,
					"item": map[string]any{"type": "function_call", "id": "fc_" + tcs.Name, "call_id": tcs.ID,
						"name": tcs.Name, "arguments": "", "status": "in_progress"},
				})
			}
		}
	}
}

// reasoningDelta reads reasoning text from either the chat-style
// reasoning_content or the Responses-style reasoning delta field.
func reasoningDelta(delta map[string]any) string {
	if r, ok := delta["reasoning_content"].(string); ok && r != "" {
		return r
	}
	if r, ok := delta["reasoning"].(string); ok && r != "" {
		return r
	}
	return ""
}

// Complete emits the closing output items and response.completed.
func (s *SSEWriter) Complete(st *StreamState, usage Usage) {
	if st.ReasoningEmitted {
		text := st.Reasoning.String()
		rsID := "rs_" + s.RespID
		s.Event("response.reasoning_summary_text.done", map[string]any{
			"type": "response.reasoning_summary_text.done", "item_id": rsID, "output_index": 0, "summary_index": 0, "text": text,
		})
		s.Event("response.reasoning_summary_part.done", map[string]any{
			"type": "response.reasoning_summary_part.done", "item_id": rsID, "output_index": 0, "summary_index": 0,
			"part": map[string]any{"type": "summary_text", "text": text},
		})
		s.Event("response.output_item.done", map[string]any{
			"type": "response.output_item.done", "output_index": 0,
			"item": map[string]any{"id": rsID, "type": "reasoning", "status": "completed",
				"summary": []any{map[string]any{"type": "summary_text", "text": text}}},
		})
	}
	if st.TextEmitted {
		text := st.Text.String()
		s.Event("response.output_text.done", map[string]any{
			"type": "response.output_text.done", "item_id": s.MsgID, "output_index": 0, "content_index": 0, "text": text,
		})
		s.Event("response.content_part.done", map[string]any{
			"type": "response.content_part.done", "item_id": s.MsgID, "output_index": 0, "content_index": 0,
			"part": map[string]any{"type": "output_text", "text": text, "annotations": []any{}},
		})
		s.Event("response.output_item.done", map[string]any{
			"type": "response.output_item.done", "output_index": 0,
			"item": map[string]any{"id": s.MsgID, "type": "message", "role": "assistant", "status": "completed",
				"content": []any{map[string]any{"type": "output_text", "text": text, "annotations": []any{}}}},
		})
	}
	// Emit completion for each tool call in output_index order.
	if len(st.ToolCalls) > 0 {
		// Collect and sort by OutputIdx to ensure deterministic event order.
		type callWithIdx struct {
			idx int
			tcs *toolCallState
		}
		var ordered []callWithIdx
		for _, tcs := range st.ToolCalls {
			ordered = append(ordered, callWithIdx{idx: tcs.OutputIdx, tcs: tcs})
		}
		// Simple insertion sort (N is small, typically < 10).
		for i := 1; i < len(ordered); i++ {
			j := i
			for j > 0 && ordered[j].idx < ordered[j-1].idx {
				ordered[j], ordered[j-1] = ordered[j-1], ordered[j]
				j--
			}
		}
		for _, c := range ordered {
			tcs := c.tcs
			args := tcs.Args.String()
			s.Event("response.function_call_arguments.done", map[string]any{
				"type": "response.function_call_arguments.done", "item_id": "fc_" + tcs.Name, "output_index": tcs.OutputIdx, "arguments": args,
			})
			s.Event("response.output_item.done", map[string]any{
				"type": "response.output_item.done", "output_index": tcs.OutputIdx,
				"item": map[string]any{"type": "function_call", "id": "fc_" + tcs.Name, "call_id": tcs.ID,
					"name": tcs.Name, "arguments": args, "status": "completed"},
			})
		}
	}
	s.Event("response.completed", map[string]any{
		"type": "response.completed",
		"response": map[string]any{
			"id": s.RespID, "object": "response", "created_at": time.Now().Unix(), "status": "completed",
			"model": s.Model, "output": []any{}, "output_text": st.Text.String(),
			"usage": UsageToResponses(usage),
		},
	})
}
