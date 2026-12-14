package store

import (
	"fmt"
	"strings"
)

type EntryStatus string

const (
	EntryPending    EntryStatus = "pending"
	EntryInProgress EntryStatus = "in_progress"
	EntryCompleted  EntryStatus = "completed"

	EntryDeleted EntryStatus = "deleted"
)

func (s EntryStatus) Open() bool { return s == EntryPending || s == EntryInProgress }

const (
	HolderYou   = "you"
	HolderOwner = "owner"
)

// Holder reads a prose carrier as the owner's wherever it names the owner.
func (e Entry) Holder() string {
	if strings.Contains(strings.ToLower(e.Carrier), HolderOwner) {
		return HolderOwner
	}
	return HolderYou
}

type Entry struct {
	ID          string      `json:"id"`
	Title       string      `json:"title"`
	Description string      `json:"description"`
	Status      EntryStatus `json:"status"`

	// Carrier holds whose move is next: you or owner. Older rows hold free text.
	Carrier string `json:"carrier"`

	BlockedBy []string `json:"blockedBy"`

	Anchor string `json:"anchor"`

	TaskID    string `json:"taskId,omitempty"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
	ClosedAt  string `json:"closedAt,omitempty"`

	ClosedHow string `json:"closedHow,omitempty"`
}

type EntryInput struct {
	Title       string
	Description string
	Carrier     string
	BlockedBy   []string
	Anchor      string
	TaskID      string
}

type EntryPatch struct {
	Title       *string
	Description *string
	Status      *EntryStatus
	Carrier     *string
	BlockedBy   *[]string
	Anchor      *string
}

const entryColumns = "id, title, description, status, carrier, blocked_by, anchor, " +
	"created_at, updated_at, closed_at, closed_how, task_id"

func scanEntry(sc interface{ Scan(...any) error }) (Entry, error) {
	var e Entry
	var blocked string
	err := sc.Scan(&e.ID, &e.Title, &e.Description, &e.Status, &e.Carrier, &blocked,
		&e.Anchor, &e.CreatedAt, &e.UpdatedAt, &e.ClosedAt, &e.ClosedHow, &e.TaskID)
	e.BlockedBy = parseList(blocked)
	return e, err
}

func (s *Store) OpenEntry(in EntryInput) (Entry, error) {
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return Entry{}, fmt.Errorf("an entry needs an outcome for its title")
	}
	id, err := s.nextID(seqLedger)
	if err != nil {
		return Entry{}, err
	}
	at := now()
	e := Entry{
		ID: id, Title: title, Description: strings.TrimSpace(in.Description),
		Status: EntryPending, Carrier: strings.TrimSpace(in.Carrier),
		BlockedBy: cleanIDs(in.BlockedBy), Anchor: strings.TrimSpace(in.Anchor),
		TaskID: strings.TrimSpace(in.TaskID), CreatedAt: at, UpdatedAt: at,
	}
	_, err = s.q.Exec(`INSERT INTO ledger (`+entryColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.ID, e.Title, e.Description, e.Status, e.Carrier, jsonList(e.BlockedBy),
		e.Anchor, e.CreatedAt, e.UpdatedAt, "", "", e.TaskID)
	return e, err
}

func (s *Store) UpdateEntry(id string, patch EntryPatch) (Entry, error) {
	e, err := s.GetEntry(id)
	if err != nil {
		return Entry{}, err
	}
	if !e.Status.Open() {
		return Entry{}, fmt.Errorf("%s was closed %s (%s)", id, e.ClosedAt, e.ClosedHow)
	}
	if patch.Title != nil && strings.TrimSpace(*patch.Title) != "" {
		e.Title = strings.TrimSpace(*patch.Title)
	}
	if patch.Description != nil {
		e.Description = strings.TrimSpace(*patch.Description)
	}
	if patch.Status != nil {
		if !patch.Status.Open() {
			return Entry{}, fmt.Errorf("closing is CloseEntry's, not an update")
		}
		e.Status = *patch.Status
	}
	if patch.Carrier != nil {
		e.Carrier = strings.TrimSpace(*patch.Carrier)
	}
	if patch.BlockedBy != nil {
		e.BlockedBy = cleanIDs(*patch.BlockedBy)
	}
	if patch.Anchor != nil {
		e.Anchor = strings.TrimSpace(*patch.Anchor)
	}
	e.UpdatedAt = now()
	_, err = s.q.Exec(`UPDATE ledger SET title = ?, description = ?, status = ?,
		carrier = ?, blocked_by = ?, anchor = ?, updated_at = ? WHERE id = ?`,
		e.Title, e.Description, e.Status, e.Carrier, jsonList(e.BlockedBy), e.Anchor,
		e.UpdatedAt, e.ID)
	return e, err
}

func (s *Store) CloseEntry(id string, status EntryStatus, how string) (Entry, error) {
	if status.Open() || status == "" {
		return Entry{}, fmt.Errorf("an entry closes as completed or deleted, not %q", status)
	}
	e, err := s.GetEntry(id)
	if err != nil {
		return Entry{}, err
	}
	if !e.Status.Open() {
		return Entry{}, fmt.Errorf("%s was already closed %s (%s)", id, e.ClosedAt, e.ClosedHow)
	}
	e.Status = status
	e.ClosedAt = now()
	e.UpdatedAt = e.ClosedAt
	e.ClosedHow = strings.TrimSpace(how)
	_, err = s.q.Exec(`UPDATE ledger SET status = ?, closed_at = ?, closed_how = ?,
		updated_at = ? WHERE id = ?`, e.Status, e.ClosedAt, e.ClosedHow, e.UpdatedAt, e.ID)
	return e, err
}

func (s *Store) GetEntry(id string) (Entry, error) {
	row := s.q.QueryRow(`SELECT `+entryColumns+` FROM ledger WHERE id = ?`,
		strings.TrimSpace(id))
	e, err := scanEntry(row)
	if err != nil {
		return Entry{}, fmt.Errorf("no ledger entry %q", id)
	}
	return e, nil
}

func (s *Store) OpenEntries() ([]Entry, error) { return s.openEntries("") }

func (s *Store) OpenEntriesFor(taskID string) ([]Entry, error) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return []Entry{}, nil
	}
	return s.openEntries(" AND task_id = ?", taskID)
}

// OpenEntryNamed returns the entry by id when it is open.
func (s *Store) OpenEntryNamed(id string) (Entry, bool) {
	entry, err := s.GetEntry(id)
	if err != nil || !entry.Status.Open() {
		return Entry{}, false
	}
	return entry, true
}

func (s *Store) EntryUnder(taskID string) string {
	entries, err := s.OpenEntriesFor(taskID)
	if err != nil || len(entries) != 1 {
		return ""
	}
	return entries[0].ID
}

func (s *Store) SpanOwed() string {
	entries, err := s.OpenEntries()
	if err != nil {
		return ""
	}
	span := ""
	for _, entry := range entries {
		named := strings.TrimSpace(entry.TaskID)
		if named == "" {
			continue
		}
		if span != "" && span != named {
			return ""
		}
		span = named
	}
	return span
}

func (s *Store) openEntries(and string, args ...any) ([]Entry, error) {
	rows, err := s.q.Query(`SELECT `+entryColumns+` FROM ledger
		WHERE status IN (?, ?)`+and+` ORDER BY created_at, id`,
		append([]any{EntryPending, EntryInProgress}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := []Entry{}
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

func cleanIDs(ids []string) []string {
	out := []string{}
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" {
			out = append(out, id)
		}
	}
	return out
}

func (s *Store) ListEntries() ([]Entry, error) {
	rows, err := s.q.Query(`SELECT ` + entryColumns + ` FROM ledger
		ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := []Entry{}
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}
