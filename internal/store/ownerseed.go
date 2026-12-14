package store

import "strings"

const EventStandingUpdated = "standing.updated"

const OwnerSeedMessage = "Owner file: the profile's notes taken out"

func (s *Store) seeded() (StandingDocument, bool) {
	document, err := s.GetStandingDocument(OwnerID)
	if err != nil || document.Version > 1 || document.Notes == "" {
		return StandingDocument{}, false
	}
	owner, err := s.GetOwner()
	if err != nil || document.Notes != strings.TrimSpace(owner.Notes) {
		return StandingDocument{}, false
	}
	events, err := s.EventsForStanding(OwnerID)
	if err != nil {
		return StandingDocument{}, false
	}
	for _, event := range events {
		if event.Type == EventStandingUpdated || event.Type == EventStandingHandEdited {
			return StandingDocument{}, false
		}
	}
	return document, true
}

func (s *Store) settleOwnerSeed() {
	if _, ok := s.seeded(); !ok {
		return
	}
	if s.treeOn() {
		_, _ = s.ReadBackEdits()
	}
	held, release := s.holdTree()
	defer release()
	document, ok := held.seeded()
	if !ok {
		return
	}
	empty := ""
	if err := held.Tx(func(tx *Store) error {
		updated, changed, err := tx.UpdateStandingDocument(OwnerID, StandingUpdate{Notes: &empty})
		if err != nil || len(changed) == 0 {
			return err
		}
		return tx.Append(EventStandingUpdated, EventIDs{StandingID: OwnerID}, map[string]any{
			"id": OwnerID, "version": updated.Version, "notes": updated.Notes, "chars": 0,
			"by": "system", "fields": changed,
			"was": document.Notes, "why": "profile_seed",
		})
	}); err != nil {
		return
	}
	if held.treeOn() {
		held.commitNoting(OwnerSeedMessage, held.takePending())
	}
}
