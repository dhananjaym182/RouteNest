package egress

import "testing"

func TestResolveReadOnlyDoesNotAdvanceRoundRobin(t *testing.T) {
	global := Profile{ID: "global", Proxies: []string{"http://proxy-a:1", "http://proxy-b:2"}}
	resolver := newTestResolver(t, nil, global)
	target := testTarget(t, "https://api.example.com/v1")

	first, err := resolver.ResolveReadOnly("p", Override{}, target)
	if err != nil {
		t.Fatal(err)
	}
	second, err := resolver.ResolveReadOnly("p", Override{}, target)
	if err != nil {
		t.Fatal(err)
	}
	if first.Endpoint != second.Endpoint {
		t.Fatalf("read-only resolution advanced the counter: %q then %q", first.Endpoint, second.Endpoint)
	}

	actual, err := resolver.Resolve("p", Override{}, target)
	if err != nil {
		t.Fatal(err)
	}
	if actual.Endpoint != first.Endpoint {
		t.Fatalf("next real resolution = %q, preview = %q", actual.Endpoint, first.Endpoint)
	}
	next, err := resolver.Resolve("p", Override{}, target)
	if err != nil {
		t.Fatal(err)
	}
	if next.Endpoint == actual.Endpoint {
		t.Fatalf("real resolution did not advance round-robin: %q then %q", actual.Endpoint, next.Endpoint)
	}
}
