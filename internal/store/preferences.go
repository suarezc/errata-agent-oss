package store

import (
	"errors"
	"strings"
)

func (s *Store) syncOwnerDocument(owner Owner) error {
	title := strings.TrimSpace(owner.Name)
	if title == "" {
		return nil
	}
	aliases := ownerAliases(owner)
	existing, err := s.GetStandingDocument(OwnerID)
	if errors.Is(err, ErrNotFound) {
		_, err := s.CreateStandingDocument(StandingInput{
			ID: OwnerID, Title: title, Kind: KindPerson, Aliases: aliases,
		})
		return err
	}
	if err != nil {
		return err
	}
	if existing.Title == title && strings.Join(existing.Aliases, "\x00") ==
		strings.Join(aliases, "\x00") {
		return nil
	}
	_, _, err = s.UpdateStandingDocument(OwnerID, StandingUpdate{
		Title: &title, Aliases: &aliases,
	})
	return err
}

func ownerAliases(owner Owner) []string {
	name := strings.TrimSpace(owner.Name)
	if name == "" {
		return nil
	}
	out := []string{name}
	if parts := strings.Fields(name); len(parts) > 1 {
		out = append(out, parts[0])
	}
	return out
}
