package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"errata-agent/internal/readable"
)

const (
	RecordStanding = "standing"

	RecordRollup = "rollup"

	RecordAnswer = "answer"

	RecordDocument = "document"

	RecordStep = "step"

	RecordQuestion = "question"

	RecordFact = "fact"

	RecordMessage = "message"

	RecordReference = "reference"
)

const (
	RecordFromOwner = "owner"
	RecordFromAgent = "agent"
)

type MessageKinds struct{ Inbound, Outbound string }

var MessageEvents = MessageKinds{Inbound: "channel.inbound", Outbound: "channel.outbound"}

const RecordCandidates = 200

type RecordHit struct {
	ID string

	Kind string

	TaskID string

	Title string

	Body string

	At string

	Retrieved string

	hit   string
	score float64
	fused float64
}

func (h RecordHit) Key() string { return h.hit }

// SearchRecord is the word ranking alone, over every kind in the index.
func (s *Store) SearchRecord(words []string) ([]RecordHit, error) {
	return s.documents(words, "", nil)
}

const recordTieBreak = 0.2

const recordRank = "bm25(record_fts, 4.0, 4.0, 1.0)"

func (s *Store) documents(words []string, where string, args []any) ([]RecordHit, error) {
	match := matchExpression(WithoutStopWords(words))
	if match == "" {
		return nil, nil
	}
	args = append(append([]any{match}, args...), recordTieBreak, RecordCandidates)
	rows, err := s.q.Query(documentsQuery(where), args...)
	if err != nil {
		return nil, err
	}
	return s.rankedDocuments(rows)
}

func documentsQuery(where string) string {
	return `WITH matched AS MATERIALIZED (
		   SELECT hit, id, kind, task, at, retrieved, title, body, body = '' AS head,
		          ` + recordRank + ` AS rank
		   FROM record_fts WHERE record_fts MATCH ?` + where + `),
		 documents AS (
		   SELECT hit, id, kind, task, at, retrieved, body,
		          group_concat(CASE WHEN head THEN title END) AS title,
		          count(CASE WHEN head THEN 1 END) AS heads,
		          total(CASE WHEN head THEN rank END) AS head,
		          min(CASE WHEN head THEN NULL ELSE rank END) AS passage
		   FROM matched GROUP BY hit)
		 SELECT hit, id, kind, task, at, retrieved, body, title, heads, passage IS NOT NULL,
		        min(head, coalesce(passage, 0)) + ? * max(head, coalesce(passage, 0)) AS score
		 FROM documents ORDER BY score, hit LIMIT ?`
}

func (s *Store) rankedDocuments(rows *sql.Rows) ([]RecordHit, error) {
	defer rows.Close()
	out, missing := []RecordHit{}, []string{}
	for rows.Next() {
		var hit RecordHit
		var title *string
		var heads int
		var passage bool
		if err := rows.Scan(&hit.hit, &hit.ID, &hit.Kind, &hit.TaskID, &hit.At,
			&hit.Retrieved, &hit.Body, &title, &heads, &passage, &hit.score); err != nil {
			return nil, err
		}
		if !passage {
			hit.Body = ""
		}
		if title != nil {
			hit.Title = *title
		}
		if heads == 0 || !passage {
			missing = append(missing, hit.hit)
		}
		out = append(out, hit)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	if err := s.fillHeads(out, missing); err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.score != b.score {
			return a.score < b.score
		}
		if a.At != b.At {
			return a.At > b.At
		}
		return a.hit < b.hit
	})
	return out, nil
}

func (s *Store) fillHeads(hits []RecordHit, keys []string) error {
	asked, args := map[string]bool{}, []any{}
	for _, key := range keys {
		if !asked[key] {
			asked[key] = true
			args = append(args, key)
		}
	}
	if len(args) == 0 {
		return nil
	}
	query := `SELECT hit, coalesce(group_concat(CASE WHEN body = '' THEN title END), ''),
		        min(CASE WHEN body = '' THEN NULL ELSE seq END), body
		 FROM record_pieces WHERE hit IN (` + placeholders(len(args)) + `) GROUP BY hit`
	rows, err := s.q.Query(query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	type head struct{ title, lead string }
	found := map[string]head{}
	for rows.Next() {
		var key, title, body string
		var lead *int64
		if err := rows.Scan(&key, &title, &lead, &body); err != nil {
			return err
		}
		if lead == nil {
			body = ""
		}
		found[key] = head{title: title, lead: body}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range hits {
		if !asked[hits[i].hit] {
			continue
		}
		one := found[hits[i].hit]
		hits[i].Title = one.title
		if hits[i].Body == "" {
			hits[i].Body = one.lead
		}
	}
	return nil
}

func matchExpression(words []string) string {
	terms := make([]string, 0, len(words))
	for _, word := range words {
		word = strings.TrimSpace(strings.ToLower(word))
		if word == "" || !hasLetterOrDigit(word) {
			continue
		}
		terms = append(terms, `"`+strings.ReplaceAll(word, `"`, `""`)+`"*`)
	}
	return strings.Join(terms, " OR ")
}

func hasLetterOrDigit(word string) bool {
	for _, r := range word {
		if r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r > 127 {
			return true
		}
	}
	return false
}

type indexed struct {
	Hit    string
	ID     string
	Kind   string
	TaskID string
	Title  string

	Heading   string
	At        string
	Retrieved string
	Passages  []string

	Raw bool

	// Goal is embedded with a message and never indexed for words.
	Goal string
}

func (s *Store) reindex(root string, pieces []indexed) error {
	if strings.TrimSpace(root) == "" {
		return nil
	}
	if err := s.Tx(func(tx *Store) error {
		if err := tx.dropPieces(root); err != nil {
			return err
		}
		return tx.write(pieces)
	}); err != nil {
		return err
	}
	s.afterCommit(func() { s.nudgeVectors(root, pieces) })
	return nil
}

// dropPieces removes root's head row and any root#N passage row an older index
// may hold; the range on hit uses record_pieces_hit, where LIKE would not.
// record_fts goes first, while record_pieces still holds its values.
func (s *Store) dropPieces(root string) error {
	if _, err := s.q.Exec(
		`DELETE FROM record_fts WHERE rowid IN (
		   SELECT seq FROM record_pieces WHERE hit = ? OR (hit >= ? AND hit < ?))`,
		root, root+"#", root+"$"); err != nil {
		return err
	}
	_, err := s.q.Exec(
		`DELETE FROM record_pieces WHERE hit = ? OR (hit >= ? AND hit < ?)`,
		root, root+"#", root+"$")
	return err
}

func (s *Store) write(pieces []indexed) error {
	for _, piece := range pieces {
		rows := []string{}
		for _, passage := range piece.Passages {
			if strings.TrimSpace(passage) != "" {
				rows = append(rows, passage)
			}
		}
		// A piece with no passages and no title or heading has nothing to
		// find it by, so it writes no row at all; a raw page keeps its head
		// row even with no passages.
		if len(rows) == 0 && strings.TrimSpace(piece.Title) == "" &&
			strings.TrimSpace(piece.Heading) == "" {
			continue
		}
		if err := s.indexRow(piece, piece.Title, piece.Heading, ""); err != nil {
			return err
		}
		for _, passage := range rows {
			if err := s.indexRow(piece, "", "", passage); err != nil {
				return err
			}
		}
	}
	return nil
}

// indexRow writes one record_pieces row and the record_fts row at the same
// rowid; the external-content fts5 table keeps no copy of its own.
func (s *Store) indexRow(piece indexed, title, heading, body string) error {
	seq, err := s.inserted(
		`INSERT INTO record_pieces (title, heading, body, hit, id, kind, task, at, retrieved)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		title, heading, body, piece.Hit, piece.ID, piece.Kind, piece.TaskID, piece.At,
		piece.Retrieved)
	if err != nil {
		return err
	}
	_, err = s.q.Exec(
		`INSERT INTO record_fts (rowid, title, heading, body, hit, id, kind, task, at, retrieved)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		seq, title, heading, body, piece.Hit, piece.ID, piece.Kind, piece.TaskID, piece.At,
		piece.Retrieved)
	return err
}

func (s *Store) indexArtifact(a Artifact) error {
	if err := s.writePage(a); err != nil {
		return err
	}
	if a.Kind == KindAnswer {
		sent, err := s.sentAnswers(a.ID)
		if err != nil {
			return err
		}
		if sent[a.ID] && !undelivered(a) {
			return s.reindex(a.ID, nil)
		}
	}
	return s.reindex(a.ID, artifactPassages(a))
}

// AnswerEvents are the events that say an answer went to the owner. A sent
// answer is indexed through its channel.outbound rows, which hold what the
// owner saw, and not again as an answer.
var AnswerEvents = struct{ Told, Said string }{Told: "step.told", Said: "loop.said"}

// DeliverySent is the channel status of a step.told delivery that went out.
const DeliverySent = "sent"

func undelivered(a Artifact) bool {
	_, held := a.Meta[MetaUndelivered]
	return held
}

// answerSent reads one AnswerEvents row. A step.told row that names no
// channels is an answer that went out.
func answerSent(eventType string, payload []byte) bool {
	switch eventType {
	case AnswerEvents.Told:
		var told struct {
			Channels []struct {
				Status string `json:"status"`
			} `json:"channels"`
		}
		if json.Unmarshal(payload, &told) != nil {
			return false
		}
		if told.Channels == nil {
			return true
		}
		for _, one := range told.Channels {
			if one.Status == DeliverySent {
				return true
			}
		}
	case AnswerEvents.Said:
		var said struct {
			Sent bool `json:"sent"`
		}
		return json.Unmarshal(payload, &said) == nil && said.Sent
	}
	return false
}

// sentAnswers answers which of ids an AnswerEvents row says went out; with no
// ids it reads every such row.
func (s *Store) sentAnswers(ids ...string) (map[string]bool, error) {
	args := []any{AnswerEvents.Told, AnswerEvents.Said}
	where := ""
	if len(ids) > 0 {
		where = " AND artifact_id IN (" + placeholders(len(ids)) + ")"
		for _, id := range ids {
			args = append(args, id)
		}
	}
	rows, err := s.q.Query(`SELECT artifact_id, type, payload FROM events
		WHERE type IN (?, ?) AND artifact_id IS NOT NULL`+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id, eventType, payload string
		if err := rows.Scan(&id, &eventType, &payload); err != nil {
			return nil, err
		}
		if answerSent(eventType, []byte(payload)) {
			out[id] = true
		}
	}
	return out, rows.Err()
}

func artifactPassages(a Artifact) []indexed {
	if a.Kind == KindReference {
		return referencePassages(a)
	}
	kind := ""
	switch {
	case a.Kind == KindAnswer:
		kind = RecordAnswer

	case a.Kind == KindQuestion:
		kind = RecordQuestion
	case a.Kind == KindDigest:

		kind = RecordDocument
	case IsDocument(a):
		kind = RecordDocument
	default:
		return nil
	}
	heading := ""
	body := a.Body
	raw := a.Kind == KindSource || a.Kind == KindEvidence
	if a.Kind == KindSource {
		// open reads the page again for current facts; the saved body is a
		// copy of what it said when it was read, so only the title, heading
		// and URL go in the word index.
		heading = strings.TrimSpace(readable.Heading(body) + "\n" + PageURL(a.Meta))
	}
	if kind == RecordQuestion {

		if answer, _ := a.Meta["answer"].(string); strings.TrimSpace(answer) != "" {
			body += "\n\nThe owner answered: " + answer
		}
	}
	task := ""
	if a.TaskID != nil {
		task = *a.TaskID
	}
	var passages []string
	if a.Kind != KindSource {
		passages = paragraphsOf(body)
	}
	return []indexed{{
		Hit: a.ID, ID: a.ID, Kind: kind, TaskID: task, Title: a.Title,
		Heading: heading, At: a.CreatedAt, Retrieved: RetrievedFromMeta(a.Meta),
		Passages: passages, Raw: raw,
	}}
}

// PageURL is the address open stored with a page it read, or empty.
func PageURL(meta map[string]any) string {
	url, _ := meta["url"].(string)
	return strings.TrimSpace(url)
}

func (s *Store) indexStanding(d StandingDocument) error {
	return s.reindex(d.ID, standingPassages(d))
}

func standingPassages(d StandingDocument) []indexed {
	if d.Kind == KindPreferences && d.Completed() {
		return nil
	}
	switch d.Kind {
	case KindOnePager:
		return []indexed{{
			Hit: d.ID, ID: d.ID, Kind: RecordFact, Title: d.Title, At: d.UpdatedAt,
			Passages: linesOf(d.Notes),
		}}
	}
	heading := SearchAliases(d)
	if typ := strings.TrimSpace(d.Type); typ != "" {
		heading = append([]string{typ}, heading...)
	}
	kind := RecordStanding
	if IsRollup(d.Kind) {
		kind = RecordRollup
	}
	return []indexed{{
		Hit: d.ID, ID: d.ID, Kind: kind, Title: d.Title,

		Heading:  strings.Join(heading, ", "),
		At:       d.UpdatedAt,
		Passages: paragraphsOf(strings.TrimSpace(d.Brief + "\n\n" + d.Notes)),
	}}
}

func (s *Store) indexStep(id, taskID, title, summary, at string) error {
	return s.reindex(id, stepPieces(id, taskID, title, summary, at))
}

func stepPieces(id, taskID, title, summary, at string) []indexed {
	return []indexed{{
		Hit: id, ID: id, Kind: RecordStep, TaskID: taskID, Title: title,
		At: at, Passages: []string{summary},
	}}
}

func (s *Store) indexMessage(eventID int64, eventType, taskID, payload, at string) error {
	pieces := messagePieces(eventID, eventType, taskID, payload, at)
	if len(pieces) == 0 {
		return nil
	}
	if task := pieces[0].TaskID; task != "" {
		if err := s.q.QueryRow("SELECT goal FROM tasks WHERE id = ?", task).
			Scan(&pieces[0].Goal); err != nil && err != sql.ErrNoRows {
			return err
		}
	}
	return s.reindex(messageKey(eventID), pieces)
}

func messageKey(eventID int64) string { return fmt.Sprintf("msg%d", eventID) }

func messagePieces(eventID int64, eventType, taskID, payload, at string) []indexed {
	var said struct {
		Text   string `json:"text"`
		TaskID string `json:"taskId"`
	}
	_ = json.Unmarshal([]byte(payload), &said)
	if strings.TrimSpace(said.Text) == "" {
		return nil
	}
	who := RecordFromAgent
	if eventType == MessageEvents.Inbound {
		who = RecordFromOwner
	}
	if said.TaskID == "" {
		said.TaskID = taskID
	}
	return []indexed{{
		Hit: messageKey(eventID), ID: RecordMessage, Kind: who, TaskID: said.TaskID,
		Title: at, At: at, Passages: []string{said.Text},
	}}
}

func paragraphsOf(body string) []string {
	out := []string{}
	for _, block := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n\n") {
		if block = strings.TrimSpace(block); block != "" {
			out = append(out, block)
		}
	}
	return out
}

func linesOf(text string) []string {
	out := []string{}
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

const RecordIndexBuilt = "record_index_built"

const RecordIndexVersion = "8"

type Rebuilt struct {
	Rows     int `json:"rows"`
	Passages int `json:"passages"`
}

func (s *Store) RebuildIndex() (Rebuilt, error) {
	_, _ = s.ReadBackEdits()
	var done Rebuilt
	err := s.Tx(func(tx *Store) error {
		if _, err := tx.q.Exec("DELETE FROM record_fts"); err != nil {
			return err
		}
		if _, err := tx.q.Exec("DELETE FROM record_pieces"); err != nil {
			return err
		}
		documents, err := tx.standingWhere("", 0)
		if err != nil {
			return err
		}
		for _, d := range documents {
			if err := tx.write(standingPassages(d)); err != nil {
				return err
			}
			done.Rows++
		}
		preferences, err := tx.PreferenceFiles()
		if err != nil {
			return err
		}
		for _, file := range preferences {
			if err := tx.write(preferencePassages(file)); err != nil {
				return err
			}
			done.Rows++
		}
		artifacts, err := collectArtifacts(tx.q.Query(
			"SELECT " + artifactColumns + " FROM artifacts ORDER BY id ASC"))
		if err != nil {
			return err
		}
		sent, err := tx.sentAnswers()
		if err != nil {
			return err
		}
		for _, a := range artifacts {
			if a.Kind == KindAnswer && sent[a.ID] && !undelivered(a) {
				continue
			}
			if err := tx.write(artifactPassages(a)); err != nil {
				return err
			}
			done.Rows++
		}
		steps, err := tx.q.Query(
			`SELECT id, task_id, title, summary, COALESCE(finished_at, created_at)
			 FROM steps WHERE summary <> '' ORDER BY id ASC`)
		if err != nil {
			return err
		}
		type line struct{ id, task, title, summary, at string }
		lines := []line{}
		for steps.Next() {
			var l line
			if err := steps.Scan(&l.id, &l.task, &l.title, &l.summary, &l.at); err != nil {
				steps.Close()
				return err
			}
			lines = append(lines, l)
		}
		steps.Close()
		if err := steps.Err(); err != nil {
			return err
		}
		for _, l := range lines {
			if err := tx.write(stepPieces(l.id, l.task, l.title, l.summary, l.at)); err != nil {
				return err
			}
			done.Rows++
		}
		said, err := tx.q.Query(
			`SELECT id, task_id, type, payload, at FROM events
			 WHERE type IN (?, ?) ORDER BY id ASC`,
			MessageEvents.Inbound, MessageEvents.Outbound)
		if err != nil {
			return err
		}
		type message struct {
			id                        int64
			eventType, task, body, at string
		}
		messages := []message{}
		for said.Next() {
			var m message
			var task *string
			if err := said.Scan(&m.id, &task, &m.eventType, &m.body, &m.at); err != nil {
				said.Close()
				return err
			}
			if task != nil {
				m.task = *task
			}
			messages = append(messages, m)
		}
		said.Close()
		if err := said.Err(); err != nil {
			return err
		}
		saids := make([]Said, len(messages))
		for i, m := range messages {
			task := m.task
			saids[i], _ = SaidOfEvent(Event{Type: m.eventType, Payload: json.RawMessage(m.body),
				At: m.at, TaskID: &task})
		}
		doubled := doubledIn(saids)
		for i, m := range messages {
			if doubled[i] {
				continue
			}
			if err := tx.write(messagePieces(m.id, m.eventType, m.task, m.body, m.at)); err != nil {
				return err
			}
			done.Rows++
		}
		if err := tx.q.QueryRow(
			"SELECT count(*) FROM record_pieces WHERE body <> ''").Scan(&done.Passages); err != nil {
			return err
		}
		if err := tx.SetSetting(RecordIndexBuilt, RecordIndexVersion+" "+now()); err != nil {
			return err
		}
		tx.afterCommit(func() { s.nudgeVectors("", nil) })
		return nil
	})
	return done, err
}

func (s *Store) backfillRecordIndex() error {
	done, _, err := s.Setting(RecordIndexBuilt)
	if err != nil {
		return err
	}
	if version, _, found := strings.Cut(strings.TrimSpace(done), " "); found &&
		version == RecordIndexVersion {
		return nil
	}
	_, err = s.RebuildIndex()
	return err
}
