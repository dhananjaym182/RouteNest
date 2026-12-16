package openaicompat

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"routenest/internal/provideradapters"
)

func TestAdapterInvokesOpenAICompatibleEndpoint(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Method != http.MethodPost {
			t.Fatalf("request = %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer oauth-token" {
			t.Fatalf("authorization = %q", got)
		}
		if got := r.Header.Get("X-Test"); got != "connection" {
			t.Fatalf("merged header = %q", got)
		}
		body, _ := io.ReadAll(r.Body)
		if string(body) != `{"model":"m"}` {
			t.Fatalf("body = %s", body)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	resp, err := New().Invoke(context.Background(), provideradapters.Invocation{
		HTTP: srv.Client(), BaseURL: srv.URL + "/v1", APIKey: "api-key",
		Headers:    map[string]string{"X-Test": "provider"},
		Credential: provideradapters.Credential{Token: "oauth-token", Headers: map[string]string{"X-Test": "connection"}},
		Body:       []byte(`{"model":"m"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
}

func TestAdapterPreparesBodyFromParams(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatalf("decode body: %v", err)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	resp, err := New().Invoke(context.Background(), provideradapters.Invocation{
		HTTP: srv.Client(), BaseURL: srv.URL,
		Params: map[string]any{
			"model": "m", "messages": []any{}, "stream": false,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got["model"] != "m" {
		t.Fatalf("prepared body = %#v", got)
	}
}

func TestAdapterSpeaksAnthropicWhenProtocolSelected(t *testing.T) {
	var path, apiKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		apiKey = r.Header.Get("x-api-key")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"content":[{"type":"text","text":"converted"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`))
	}))
	defer srv.Close()

	resp, err := New().Invoke(context.Background(), provideradapters.Invocation{
		HTTP: srv.Client(), BaseURL: srv.URL, APIKey: "secret", Protocol: "anthropic",
		Params: map[string]any{"model": "m", "messages": []any{map[string]any{"role": "user", "content": "hi"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if path != "/messages" || apiKey != "secret" {
		t.Fatalf("request path=%q key=%q", path, apiKey)
	}
	var chat map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&chat); err != nil {
		t.Fatal(err)
	}
	if chat["object"] != "chat.completion" {
		t.Fatalf("response is not a chat completion: %v", chat)
	}
}

func TestAdapterRejectsProtocolWithoutParams(t *testing.T) {
	_, err := New().Invoke(context.Background(), provideradapters.Invocation{
		HTTP: http.DefaultClient, BaseURL: "http://example.invalid", Protocol: "gemini",
	})
	if err == nil {
		t.Fatal("a non-chat protocol without params must fail")
	}
}
