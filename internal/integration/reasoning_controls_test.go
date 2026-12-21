package integration

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"routenest/internal/admin"
	"routenest/internal/config"
	"routenest/internal/requestlog"
	"routenest/internal/routing"
)

func TestMappedOfferingAdvertisesAndRoutesItsOwnLevels(t *testing.T) {
	const model = "writer"
	installPool(t, []Model{{ID: model, Provider: "Mapped", Source: "provider", Cost: "pass", Status: "active"}})
	installEnforceConfig(t, func(cfg *admin.ProxyConfig) {
		cfg.ProviderModelPrefixes = map[string]string{"mapped": "mapped_reasoning"}
		cfg.ModelAliases = []config.ModelAlias{{Alias: "author", Target: "mapped/writer"}}
	})
	installProviders(t, &CustomProvider{ID: "mapped_reasoning", Name: "Mapped", BaseURL: "http://mapped.test/v1", APIKey: "stub", APIProtocol: "anthropic", ModelIDs: []string{model}, ModelMap: map[string]string{model: "claude-opus-4-7"}, Enabled: true})
	captured := make(chan map[string]any, 2)
	installTransport(t, func(req *http.Request) *http.Response {
		var body map[string]any
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		captured <- body
		return stubResp(req, 200, `{"content":[{"type":"text","text":"served"}],"stop_reason":"end_turn"}`)
	})
	url := protocolTestServer(t)
	listed := map[string]bool{}
	for _, row := range routing.BuildModelsList("") {
		id, _ := row["id"].(string)
		if id == model || id == "mapped/writer" || id == "author" {
			levels, _ := row["thinking_levels"].([]string)
			listed[id] = strings.Join(levels, ",") == "none,low,medium,high,xhigh,max"
		}
	}
	if !listed[model] || !listed["mapped/writer"] || !listed["author"] {
		t.Errorf("listed = %v", listed)
	}
	assertProtocolResponse(t, url, "/v1/chat/completions", `{"model":"author","reasoning_effort":"ultra","messages":[{"role":"user","content":"hi"}]}`, "served")
	body := <-captured
	output, _ := body["output_config"].(map[string]any)
	if body["model"] != "claude-opus-4-7" || output["effort"] != "max" {
		t.Fatalf("sent %v", body)
	}
	page, _ := requestlog.List(1, "")
	entry := page.Items[0]
	if entry.RequestedModel != "author" || entry.Model != "writer" || entry.UpstreamModelID != "claude-opus-4-7" || entry.RequestedReasoningEffort != "ultra" || entry.ReasoningEffort != "max" || len(entry.Attempts) != 1 || entry.Attempts[0].ReasoningEffort != "max" {
		t.Errorf("inconsistent route attribution: %+v", entry)
	}
}

func TestContextFullReportsToClientWithoutEditingToolHistory(t *testing.T) {
	const model = "tiny-window"
	installPool(t, []Model{{ID: model, Provider: "Tiny", Source: "provider", Cost: "pass", Status: "active", Context: 1024, MetaLocked: true}})
	installEnforceConfig(t, nil)
	installProviders(t, &CustomProvider{ID: "tiny_provider", Name: "Tiny", BaseURL: "http://tiny.test/v1", APIKey: "stub", ModelIDs: []string{model}, Enabled: true})
	var calls atomic.Int32
	result := strings.Repeat("tool result ", 10000) + "tail"
	installTransport(t, func(req *http.Request) *http.Response {
		if isInferenceUpstreamRequest(req) {
			calls.Add(1)
			body, _ := io.ReadAll(req.Body)
			if !strings.Contains(string(body), result) {
				t.Error("tool result was shortened while compaction was off")
			}
		}
		return stubResp(req, http.StatusBadRequest, `{"error":{"message":"Too much input","code":"context_length_exceeded"}}`)
	})
	url := protocolTestServer(t)
	for _, tc := range []struct{ path, body string }{
		{"/v1/chat/completions", `"messages":[{"role":"assistant","tool_calls":[{"id":"x","type":"function","function":{"name":"read","arguments":"{}"}}]},{"role":"tool","tool_call_id":"x","content":"` + result + `"}]`},
		{"/v1/responses", `"input":[{"type":"function_call","call_id":"x","name":"read","arguments":"{}"},{"type":"function_call_output","call_id":"x","output":"` + result + `"}]`},
		{"/v1/messages", `"max_tokens":512,"context_management":{"edits":[{"type":"clear_tool_uses_20250919","keep":{"type":"tool_uses","value":0}},{"type":"compact_20260112","trigger":{"type":"input_tokens","value":1}}]},"messages":[{"role":"assistant","content":[{"type":"tool_use","id":"x","name":"read","input":{}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"x","content":"` + result + `"}]}]`},
	} {
		status, raw := comboPost(t, url+tc.path, `{"model":"tiny-window","stream":true,`+tc.body+`}`)
		var out struct {
			Error struct{ Code, Message, Type string }
		}
		json.Unmarshal([]byte(raw), &out)
		if status != 400 || out.Error.Code != "context_length_exceeded" || out.Error.Type != "invalid_request_error" || !strings.Contains(strings.ToLower(out.Error.Message), "prompt is too long") {
			t.Errorf("%s status=%d: %.240s", tc.path, status, raw)
		}
	}
	if calls.Load() != 3 {
		t.Errorf("got %d upstream calls; want one per ingress", calls.Load())
	}
}

func TestReasoningSelectionAcrossIngresses(t *testing.T) {
	for _, mode := range []config.DispatchMode{config.DispatchModeLegacy, config.DispatchModeEnforce} {
		t.Run(string(mode), func(t *testing.T) {
			const model = "effort-test"
			installPool(t, []Model{{ID: model, Provider: "Effort", Source: "provider", Cost: "pass", Status: "active", ThinkingLevels: []string{"low", "medium", "high", "xhigh"}}})
			cfg := admin.DefaultProxyConfig()
			cfg.DispatchMode = mode
			installConfig(t, cfg)
			installProviders(t, &CustomProvider{ID: "effort_test", Name: "Effort", BaseURL: "http://effort.test/v1", APIKey: "stub", ModelIDs: []string{model}, Enabled: true})
			bodies := make(chan map[string]any, 10)
			installTransport(t, func(req *http.Request) *http.Response {
				if isInferenceUpstreamRequest(req) {
					var body map[string]any
					if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
						t.Error(err)
					}
					bodies <- body
				}
				return stubResp(req, http.StatusOK, `{"id":"ok","object":"chat.completion","model":"effort-test","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
			})
			url := protocolTestServer(t)
			for _, tc := range []struct{ path, body, requested, sent string }{
				{"/v1/chat/completions", `"reasoning":{"effort":"normal"},"messages":[{"role":"user","content":"hi"}]`, "normal", "medium"},
				{"/v1/responses", `"reasoning":{"effort":"ultra"},"input":"hi"`, "ultra", "xhigh"},
				{"/v1/messages", `"max_tokens":16384,"thinking":{"type":"adaptive"},"output_config":{"effort":"low"},"messages":[{"role":"user","content":"hi"}]`, "low", "low"},
				{"/v1/chat/completions", `"reasoningEffort":"xhigh","messages":[{"role":"user","content":"hi"}]`, "xhigh", "xhigh"},
				{"/v1/responses", `"reasoning":{"effort":"minimal"},"input":"hi"`, "minimal", ""},
			} {
				assertProtocolResponse(t, url, tc.path, `{"model":"effort-test",`+tc.body+`}`, "ok")
				body := <-bodies
				got, _ := body["reasoning_effort"].(string)
				if got != tc.sent || body["reasoning"] != nil || body["thinking"] != nil {
					t.Errorf("%s %s -> expected %q, body=%v", tc.path, tc.requested, tc.sent, body)
				}
				page, err := requestlog.List(1, "")
				if err != nil || len(page.Items) != 1 {
					t.Fatalf("no request log: %v", err)
				}
				raw, _ := json.Marshal(page.Items[0])
				var logged map[string]any
				json.Unmarshal(raw, &logged)
				sent, _ := logged["reasoningEffort"].(string)
				if logged["requestedReasoningEffort"] != tc.requested || sent != tc.sent {
					t.Errorf("%s %s -> logged request=%v sent=%v", tc.path, tc.requested, logged["requestedReasoningEffort"], sent)
				}
			}
		})
	}
}

func TestResponsesContinuationRetainsFullToolOutput(t *testing.T) {
	const model = "native-responses"
	installPool(t, []Model{{ID: model, Provider: "Native", Source: "provider", Cost: "pass", Status: "active"}})
	installEnforceConfig(t, nil)
	installProviders(t, &CustomProvider{ID: "native_test", Name: "Native", BaseURL: "http://native.test/v1", APIKey: "stub", APIProtocol: "openai-responses", ModelIDs: []string{model}, Enabled: true})
	bodies := make(chan map[string]any, 2)
	installTransport(t, func(req *http.Request) *http.Response {
		var body map[string]any
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		bodies <- body
		return stubResp(req, http.StatusOK, `{"id":"resp_upstream","status":"completed","output":[{"type":"reasoning","summary":[{"type":"summary_text","text":"visible summary"}]},{"type":"message","content":[{"type":"output_text","text":"done"}]}]}`)
	})
	large := strings.Repeat("tool result ", 82000) + "end"
	url := protocolTestServer(t)
	for _, stream := range []string{"false", "true"} {
		status, response := comboPost(t, url+"/v1/responses", `{"stream":`+stream+`,"model":"native-responses","previous_response_id":"prev","include":["message.output_text.logprobs"],"reasoning":{"effort":"xhigh","summary":"auto"},"input":[{"type":"function_call_output","call_id":"old","output":[{"type":"input_text","text":"`+large+`"}]}]}`)
		if status != 200 || !strings.Contains(response, "resp_upstream") || !strings.Contains(response, "visible summary") || !strings.Contains(response, "done") {
			t.Errorf("stream=%s, status=%d, response=%.220s", stream, status, response)
		}
	}
	body := <-bodies
	input, _ := body["input"].([]any)
	if len(input) != 1 || input[0].(map[string]any)["output"] != large || body["previous_response_id"] != "prev" {
		t.Errorf("dropped continuation, items=%d previous=%v", len(input), body["previous_response_id"])
	}
	r, _ := body["reasoning"].(map[string]any)
	include, _ := body["include"].([]any)
	if r["effort"] != "xhigh" || r["summary"] != "auto" || len(include) != 2 {
		t.Errorf("reasoning=%v include=%v", r, include)
	}
}
