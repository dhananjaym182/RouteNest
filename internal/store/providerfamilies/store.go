// Package providerfamilies persists provider-family identities and routing
// defaults. It performs no provider discovery or routing decisions.
package providerfamilies

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"routenest/internal/domain"
	"routenest/internal/platform"
)

// FileName is the durable provider-family identity and default-routing store.
const FileName = ".routenest-provider-families.json"

// ErrInvalidDocument identifies a decoded file that is not a valid family
// state object (for example JSON null, an array, or an unsupported version).
var ErrInvalidDocument = errors.New("providerfamilies: invalid state document")

// Load reads path. Missing state is a new empty versioned state; other file
// errors and malformed documents are returned so enforcement is not silently
// disabled by a damaged state file.
func Load(path string) (domain.ProviderFamilyState, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return domain.NewProviderFamilyState(), nil
		}
		return domain.ProviderFamilyState{}, err
	}
	var state domain.ProviderFamilyState
	if err := json.Unmarshal(data, &state); err != nil {
		return domain.ProviderFamilyState{}, fmt.Errorf("%w: %v", ErrInvalidDocument, err)
	}
	if err := state.Validate(); err != nil {
		return domain.ProviderFamilyState{}, fmt.Errorf("%w: %v", ErrInvalidDocument, err)
	}
	return state.Clone(), nil
}

// Save validates and atomically persists one family-state snapshot with
// restrictive permissions.
func Save(path string, state domain.ProviderFamilyState) error {
	if err := state.Validate(); err != nil {
		return fmt.Errorf("providerfamilies: refusing invalid state: %w", err)
	}
	data, err := json.MarshalIndent(state.Clone(), "", "  ")
	if err != nil {
		return err
	}
	return platform.WriteFileAtomic(path, data, 0600)
}
