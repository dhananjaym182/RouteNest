package reasoning

import "sync/atomic"

// Setting describes controls, never prompts, generated text, or encrypted items.
type Setting struct {
	Effort string
	Budget int
}

// Restrict persisted values even when a custom upstream accepts free-form input.
func label(e string) string {
	switch e {
	case "", "none", "off", "disabled", "enabled", "adaptive", "minimal", "low", "normal", "standard", "medium", "high", "xhigh", "extra-high", "extra_high", "x-high", "max", "ultra", "on", "auto":
		return e
	}
	return "other"
}

// The request-local handle follows shallow dispatch copies through legacy and
// planned retries. Body builders whitelist public fields and never forward it.
const traceKey = "__routenest_reasoning"

type trace struct{ last atomic.Pointer[Setting] }

func Track(p map[string]any) Setting {
	p[traceKey] = &trace{}
	s := Setting{Effort: label(Read(p)), Budget: integer(object(p["thinking"])["budget_tokens"])}
	return s
}

// Record runs at the body builder, after protocol conversion and budget limits.
func Record(p, body map[string]any) {
	t, _ := p[traceKey].(*trace)
	if t == nil {
		return
	}
	s := Setting{Effort: label(Read(body))}
	if thinking := object(body["thinking"]); thinking != nil {
		s.Budget = integer(thinking["budget_tokens"])
		if object(body["output_config"])["effort"] == nil {
			s.Effort = label(text(thinking["type"]))
		}
	}
	if cfg := object(object(body["generationConfig"])["thinkingConfig"]); cfg != nil {
		s.Effort = label(text(cfg["thinkingLevel"]))
		if cfg["thinkingBudget"] != nil {
			s.Budget = integer(cfg["thinkingBudget"])
			s.Effort = "enabled"
			if s.Budget == 0 {
				s.Effort = "disabled"
			}
		}
	}
	t.last.Store(&s)
}

func Sent(p map[string]any) Setting {
	if t, _ := p[traceKey].(*trace); t != nil {
		if s := t.last.Load(); s != nil {
			return *s
		}
	}
	return Setting{}
}
