package store

import (
	"database/sql"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

type StandingDocument struct {
	ID    string `json:"id"`
	Title string `json:"title"`

	Kind string `json:"kind,omitempty"`

	Type string `json:"type,omitempty"`

	Status string `json:"status"`

	Brief string `json:"brief"`

	Notes string `json:"notes"`

	Aliases []string `json:"aliases"`

	Version   int    `json:"version"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

func (d StandingDocument) Completed() bool { return d.Status == StatusCompleted }

const standingColumns = "id, title, brief, notes, version, status, created_at, updated_at, kind, aliases, type"

func scanStanding(sc interface{ Scan(...any) error }) (StandingDocument, error) {
	var d StandingDocument
	var aliases string
	err := sc.Scan(&d.ID, &d.Title, &d.Brief, &d.Notes, &d.Version,
		&d.Status, &d.CreatedAt, &d.UpdatedAt, &d.Kind, &aliases, &d.Type)
	d.Aliases = parseList(aliases)
	return d, err
}

type StandingInput struct {
	Title string
	Brief string
	Notes string

	Kind string

	Type string

	Status string

	Aliases []string

	ID string
}

func (s *Store) CreateStandingDocument(in StandingInput) (StandingDocument, error) {
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return StandingDocument{}, fmt.Errorf("a standing document needs a title")
	}
	id := strings.TrimSpace(in.ID)
	if id == "" {
		next, err := s.nextID(seqStanding)
		if err != nil {
			return StandingDocument{}, err
		}
		id = next
	}
	kind, typ := NormalKind(in.Kind)
	if named := cleanType(in.Type); named != "" {
		typ = named
	}
	if !SubjectKind(kind) {
		typ = ""
	}
	status := strings.TrimSpace(in.Status)
	if status == "" {
		status = StatusActive
	}
	if !ValidStatus(status) {
		return StandingDocument{}, fmt.Errorf("a standing document is %s or %s, not %q",
			StatusActive, StatusCompleted, status)
	}
	at := now()
	d := StandingDocument{
		ID: id, Title: title, Brief: strings.TrimSpace(in.Brief),
		Notes: strings.TrimSpace(in.Notes),
		Kind:  kind, Type: typ, Status: status, Aliases: dedupe(in.Aliases),
		CreatedAt: at, UpdatedAt: at,
	}
	if d.Notes != "" {
		d.Version = 1
	}
	d, err := s.named(d, StandingDocument{}, true)
	if err != nil {
		return StandingDocument{}, err
	}
	return s.throughFile(d, func(d StandingDocument) error {
		_, err := s.q.Exec(
			`INSERT INTO standing_documents
			   (id, title, brief, notes, version, status, created_at, updated_at, kind, aliases, type)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			d.ID, d.Title, d.Brief, d.Notes, d.Version, d.Status,
			d.CreatedAt, d.UpdatedAt, d.Kind, jsonList(d.Aliases), d.Type)
		return err
	})
}

func (s *Store) GetStandingDocument(id string) (StandingDocument, error) {
	d, err := scanStanding(s.q.QueryRow(
		"SELECT "+standingColumns+" FROM standing_documents WHERE id = ?", strings.TrimSpace(id)))
	if err == sql.ErrNoRows {
		return StandingDocument{}, notFound("standing document not found: %s", id)
	}
	return d, err
}

func (s *Store) ListStandingDocuments() ([]StandingDocument, error) {
	return s.standingWhere("WHERE "+notListed, 0)
}

func (s *Store) AllStandingDocuments() ([]StandingDocument, error) {
	return s.standingWhere("", 0)
}

func (s *Store) StandingWindow(n int) ([]StandingDocument, error) {
	active, err := s.standingWhere("WHERE status <> '"+StatusCompleted+"' AND "+notListed, 0)
	if err != nil {
		return nil, err
	}
	room := n - len(active)
	if room <= 0 {
		return active, nil
	}
	completed, err := s.standingWhere("WHERE status = '"+StatusCompleted+"' AND "+notListed, room)
	if err != nil {
		return nil, err
	}
	return append(active, completed...), nil
}

func (s *Store) CountStanding() (int, error) {
	var n int
	err := s.q.QueryRow("SELECT count(*) FROM standing_documents WHERE " + notListed).Scan(&n)
	return n, err
}

func (s *Store) standingWhere(where string, limit int) ([]StandingDocument, error) {
	query := "SELECT " + standingColumns + " FROM standing_documents " + where +
		" ORDER BY updated_at DESC, id DESC"
	args := []any{}
	if limit > 0 {
		query += " LIMIT ?"
		args = append(args, limit)
	}
	rows, err := s.q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StandingDocument{}
	for rows.Next() {
		d, err := scanStanding(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

type StandingUpdate struct {
	Title *string `json:"title"`
	Brief *string `json:"brief"`
	Notes *string `json:"notes"`

	Aliases *[]string `json:"aliases"`

	Kind *string `json:"kind"`

	Type *string `json:"type"`

	Status *string `json:"status"`
}

func (s *Store) UpdateStandingDocument(id string, update StandingUpdate) (StandingDocument, []string, error) {
	d, err := s.GetStandingDocument(id)
	if err != nil {
		return StandingDocument{}, nil, err
	}
	was := d
	changed := []string{}
	if update.Title != nil {
		title := strings.TrimSpace(*update.Title)
		if title == "" {
			return StandingDocument{}, nil, fmt.Errorf("a standing document needs a title")
		}
		if title != d.Title {
			d.Title = title
			changed = append(changed, "title")
		}
	}
	if update.Brief != nil {
		brief := strings.TrimSpace(*update.Brief)
		if brief != d.Brief {
			d.Brief = brief
			changed = append(changed, "brief")
		}
	}
	if update.Notes != nil {
		notes := strings.TrimSpace(*update.Notes)
		if notes != d.Notes {
			d.Notes = notes
			d.Version++
			changed = append(changed, "notes")
		}
	}
	if update.Aliases != nil {
		if aliases := dedupe(*update.Aliases); strings.Join(aliases, "\x00") !=
			strings.Join(d.Aliases, "\x00") {
			d.Aliases = aliases
			changed = append(changed, "aliases")
		}
	}
	subject := SubjectKind(d.Kind)
	if update.Kind != nil && subject && d.ID != OwnerID {
		kind := strings.ToLower(strings.TrimSpace(*update.Kind))
		if kind != "" && kind != d.Kind {
			if !SubjectKind(kind) {
				return StandingDocument{}, nil, fmt.Errorf("the kind of a subject is one of "+
					"%s, not %q", strings.Join(subjectKinds, ", "), kind)
			}
			d.Kind = kind
			changed = append(changed, "kind")
		}
	}
	if update.Type != nil && subject {
		if typ := cleanType(*update.Type); typ != d.Type {
			d.Type = typ
			changed = append(changed, "type")
		}
	}
	if update.Status != nil && (subject || d.Kind == KindPreferences) && d.ID != OwnerID {
		status := strings.TrimSpace(*update.Status)
		if status != "" && status != d.Status {
			if !ValidStatus(status) {
				return StandingDocument{}, nil, fmt.Errorf("a standing document is %s or %s, "+
					"not %q", StatusActive, StatusCompleted, status)
			}
			d.Status = status
			changed = append(changed, "status")
		}
	}
	d, err = s.named(d, was, true)
	if err != nil {
		return StandingDocument{}, nil, err
	}
	if !slices.Contains(changed, "aliases") &&
		strings.Join(d.Aliases, "\x00") != strings.Join(was.Aliases, "\x00") {
		changed = append(changed, "aliases")
	}
	if len(changed) == 0 {
		return d, changed, nil
	}
	d.UpdatedAt = now()
	written, err := s.throughFile(d, s.writeRow)
	if err != nil {
		return StandingDocument{}, changed, err
	}
	return written, changed, nil
}

var citedArtifact = regexp.MustCompile(`\b` + IDPattern("artifact") + `\b`)

func CitedArtifacts(text string) []string {
	return dedupe(citedArtifact.FindAllString(text, -1))
}

func (s *Store) StandingSources(id string) ([]Artifact, error) {
	d, err := s.GetStandingDocument(id)
	if err != nil {
		return nil, err
	}
	out := []Artifact{}
	for _, source := range CitedArtifacts(d.Notes) {
		artifact, err := s.GetArtifact(source)
		if err != nil {
			continue
		}
		out = append(out, artifact)
	}
	return out, nil
}

func (s *Store) TasksReadingStanding(id string) ([]Task, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return []Task{}, nil
	}

	rows, err := s.q.Query("SELECT "+taskColumns+` FROM tasks
		 WHERE id IN (SELECT task_id FROM steps WHERE inputs LIKE '%"' || ? || '"%')
		 ORDER BY created_at DESC, id DESC`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Task{}
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) StandingNamedBy(ids []string) ([]StandingDocument, error) {
	out := []StandingDocument{}
	for _, id := range ids {
		d, err := s.GetStandingDocument(id)
		if err != nil {
			continue
		}
		out = append(out, d)
	}
	return out, nil
}

func (s *Store) StandingReadByTask(taskID string) ([]StandingDocument, error) {
	steps, err := s.ListSteps(taskID)
	if err != nil {
		return nil, err
	}
	named := []string{}
	for _, step := range steps {
		named = append(named, step.Inputs...)
	}
	return s.StandingNamedBy(dedupe(named))
}

func dedupe(ids []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

const EventStandingCreated = "standing.created"

func (s *Store) environmentSources(environmentID string) ([]string, error) {
	rows, err := s.q.Query("SELECT "+prefixed(artifactColumns, "a")+` FROM artifacts a
		 JOIN tasks t ON t.id = a.task_id
		 WHERE t.environment_id = ?
		 ORDER BY a.created_at ASC, a.id ASC`, environmentID)
	all, err := collectArtifacts(rows, err)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, a := range all {
		if IsDocument(a) || (a.StepID == nil && a.Kind == KindAnswer) {
			out = append(out, a.ID)
		}
	}
	return out, nil
}
