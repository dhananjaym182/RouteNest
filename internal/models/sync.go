package models

import (
	"errors"
	"routenest/internal/catalogversion"

	"routenest/internal/accounts"
	"routenest/internal/domain"
)

// ErrEmptySource is returned by ReplaceSource when the build function produces
// no records. Nothing is written, so an empty upstream list never clears a
// catalogue.
var ErrEmptySource = errors.New("source returned an empty list")

// SourceUpdate reports what ReplaceSource changed.
type SourceUpdate struct {
	// Added lists ids present in the new list but not previously in the source.
	Added []string
	// Removed lists ids that left the source and were not already delisted.
	Removed []string
	// Total is the number of records in the new list.
	Total int
}

// ReplaceSource rebuilds the records of one synchronized source under the pool
// lock. build receives copies of the source's current records and returns the
// desired list; it must be pure, because it runs while the lock is held.
//
// Records of other sources are kept as they are. Records of this source that
// are missing from the desired list are kept and marked delisted: upstream
// removal does not delete a model, because models often keep working. Marks
// clear when the model returns, because the rebuilt record is unmarked.
func ReplaceSource(source string, build func(current []domain.Model) []domain.Model) (SourceUpdate, error) {
	var update SourceUpdate
	var err error
	Edit(func(p *domain.AccountPool) bool {
		var current []domain.Model
		for _, m := range p.Models {
			if m.Source == source {
				current = append(current, cloneModel(m))
			}
		}
		current = FilterRemovedModelRecords(p, current)
		desired := build(current)

		oldIDs := make(map[string]bool, len(current))
		currentState := make(map[string]PresenceState, len(current))
		declared := make([]string, 0, len(current))
		for _, m := range current {
			oldIDs[m.ID] = true
			currentState[m.ID] = PresenceState{Delisted: m.Delisted, Protected: m.Custom}
			declared = append(declared, m.ID)
		}
		seen := make(map[string]bool, len(desired))
		for _, m := range desired {
			seen[m.ID] = true
		}
		presence, reconcileErr := ReconcilePresence(declared, seen, currentState, map[string]int{}, ReconcilePolicy{
			MissingThreshold: 1,
			Authoritative:    true,
		})
		if reconcileErr != nil {
			err = reconcileErr
			return false
		}
		// Validate the authoritative upstream list before filtering. A successful
		// list containing only removed offerings is an intentional empty source.
		desired = FilterRemovedModelRecords(p, desired)
		toDelist := make(map[string]bool, len(presence.ToDelist))
		for _, id := range presence.ToDelist {
			toDelist[id] = true
		}

		kept := make([]domain.Model, 0, len(p.Models)+len(desired))
		for _, m := range p.Models {
			if m.Source != source {
				kept = append(kept, m)
			}
		}
		for _, m := range current {
			if seen[m.ID] {
				continue
			}
			if !m.Delisted && toDelist[m.ID] {
				update.Removed = append(update.Removed, m.ID)
			}
			if toDelist[m.ID] || m.Delisted {
				m.Delisted = true
			}
			kept = append(kept, m)
		}
		kept = append(kept, desired...)
		for _, m := range desired {
			if !oldIDs[m.ID] {
				update.Added = append(update.Added, m.ID)
			}
		}
		update.Total = len(desired)
		p.Models = kept
		if source == SourceRemote || source == SourceZen {
			p.ModelCatalogInitialized = true
		}
		return true
	})
	return update, err
}

// RemoveDelistedSource removes only delisted, non-custom records owned by the
// requested built-in source. Zen includes legacy seed rows. Sibling offerings
// with the same literal ID are preserved, as is a sibling-backed default.
func RemoveDelistedSource(id, source string) (bool, error) {
	if source != SourceRemote && source != SourceZen {
		return false, errors.New("source-aware cleanup requires remote or zen")
	}
	accounts.LoadPool()
	accounts.PoolMu.Lock()
	defer accounts.PoolMu.Unlock()

	current := accounts.Pool
	nextValue := *current
	kept := make([]domain.Model, 0, len(current.Models))
	removed := false
	for _, model := range current.Models {
		matchesSource := model.Source == source || source == SourceZen && model.Source == SourceSeed
		if model.ID == id && matchesSource && model.Delisted && !model.Custom {
			removed = true
			continue
		}
		kept = append(kept, model)
	}
	if !removed {
		return false, nil
	}
	nextValue.Models = kept
	nextValue.ModelCatalogInitialized = true
	if nextValue.DefaultModel == id {
		for _, model := range kept {
			if model.ID == id {
				return persistDelistedSourceRemoval(&nextValue, true)
			}
		}
		nextValue.DefaultModel = ""
	}
	return persistDelistedSourceRemoval(&nextValue, true)
}

func persistDelistedSourceRemoval(next *domain.AccountPool, removed bool) (bool, error) {
	if err := accounts.SavePoolCandidateStrictLocked(next); err != nil {
		return false, err
	}
	if removed {
		catalogversion.Bump()
	}
	return removed, nil
}
