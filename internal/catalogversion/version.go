// Package catalogversion provides a cheap monotonically increasing generation
// for routing-relevant catalog state. Routing caches include this value in
// their cache key, so any provider, family, model, or routing-config mutation
// invalidates derived snapshots without cross-package callbacks.
package catalogversion

import "sync/atomic"

var generation atomic.Uint64

// Bump invalidates all cached catalog projections.
func Bump() { generation.Add(1) }

// Current returns the current catalog generation.
func Current() uint64 { return generation.Load() }
