package providerreg

import (
	"reflect"
	"testing"

	"routenest/internal/deviceflow"
)

// Cline and OpenCode Zen are fully working integrations with their own auth,
// discovery, routing and fallback behavior. These invariants keep shared OAuth
// repairs from silently rehoming either integration onto the device-flow path.
func TestClineAndZenDefinitionsRemainOnTheirOwnAdapters(t *testing.T) {
	reg := Builtin()
	for _, tc := range []struct {
		id        string
		adapter   string
		protocol  string
		authFlows []string
	}{
		{id: "cline", adapter: "cline", protocol: "cline", authFlows: []string{"cline-workos", "cline-refresh-token"}},
		{id: "opencode", adapter: "opencodezen", protocol: "opencode-zen", authFlows: []string{"opencode-public", "opencode-session"}},
	} {
		p, ok := reg.Get(tc.id)
		if !ok {
			t.Fatalf("missing %s", tc.id)
		}
		if !p.RuntimeBuiltin || p.AdapterID != tc.adapter || p.Protocol != tc.protocol {
			t.Fatalf("%s moved off its adapter: %+v", tc.id, p)
		}
		if !reflect.DeepEqual(p.AuthFlows, tc.authFlows) {
			t.Fatalf("%s auth flows changed: %v", tc.id, p.AuthFlows)
		}
		if p.AuthFlow != "" {
			t.Fatalf("%s must not use the legacy device-flow connection path", tc.id)
		}
	}
	flows := deviceflow.Specs()
	for _, forbidden := range []string{"cline", "opencode", "cline-workos", "opencode-session"} {
		if _, ok := flows[forbidden]; ok {
			t.Fatalf("shared device-flow registry gained %q", forbidden)
		}
	}
}
