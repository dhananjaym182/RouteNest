package providers

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestParseWorkBuddyCatalogUsesCLIWhitelist(t *testing.T) {
	body := []byte(`{
		"code":0,
		"data":{
			"agents":[
				{"name":"other","models":["ignored"]},
				{"name":"cli","models":["fast-model","hy3","hy3","unknown-meta"]}
			],
			"models":[
				{"id":"fast-model","maxInputTokens":1000,"maxOutputTokens":100},
				{"id":"hy3","maxInputTokens":2000,"maxOutputTokens":200}
			]
		}
	}`)
	entries, err := parseWorkBuddyCatalog(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 || entries[0].ID != "fast-model" || entries[1].ID != "hy3" || entries[2].ID != "unknown-meta" {
		t.Fatalf("entries = %+v", entries)
	}
}

func TestParseWorkBuddyCatalogRejectsBusinessError(t *testing.T) {
	if _, err := parseWorkBuddyCatalog([]byte(`{"code":11102,"msg":"service info not found"}`)); err == nil {
		t.Fatal("a non-zero code must fail")
	}
}

func TestFetchWorkBuddyCatalogUsesAccountToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v3/config" {
			t.Fatalf("path = %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer real-token" {
			t.Fatalf("authorization = %q", got)
		}
		if r.Header.Get("X-Product") != "SaaS" || r.Header.Get("X-Requested-With") == "" {
			t.Fatalf("missing workbuddy headers: %v", r.Header)
		}
		_, _ = w.Write([]byte(`{"code":0,"data":{"agents":[{"name":"cli","models":["fast-model"]}],"models":[]}}`))
	}))
	defer srv.Close()
	old := workBuddyCatalogClient
	workBuddyCatalogClient = func() *http.Client { return srv.Client() }
	defer func() { workBuddyCatalogClient = old }()

	entries, err := fetchWorkBuddyAccountCatalog(srv.URL+"/v2", "real-token", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].ID != "fast-model" {
		t.Fatalf("entries = %+v", entries)
	}
}
