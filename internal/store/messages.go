package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"errata-agent/internal/turnlog"
)

const ObservationMessage = "message"

const (
	AuthorOwner = "owner"
	AuthorAgent = "agent"
)

const (
	OriginLive = "live"

	OriginBackfill = "backfill"
)

type MessageInput struct {
	Channel string

	Author string

	Body string

	Pictures []string

	At string

	TaskID string

	Origin string
}

type Message struct {
	ObservationID int64  `json:"observationId"`
	Channel       string `json:"channel,omitempty"`
	Author        string `json:"author"`
	Body          string `json:"body"`

	Pictures []string `json:"pictures,omitempty"`
	At       string   `json:"at"`
	TaskID   string   `json:"taskId,omitempty"`
	Origin   string   `json:"origin"`
	score    float64
}

func picturesText(ids []string) string {
	kept := make([]string, 0, len(ids))
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" {
			kept = append(kept, id)
		}
	}
	return strings.Join(kept, " ")
}

func pictureIDs(text string) []string {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	return strings.Fields(text)
}

func (s *Store) AddMessage(in MessageInput) (Message, error) {
	in, err := normalMessage(in)
	if err != nil {
		return Message{}, err
	}
	var out Message
	err = s.Tx(func(tx *Store) error {
		var err error
		out, err = tx.insertMessage(in)
		return err
	})
	return out, err
}

func normalMessage(in MessageInput) (MessageInput, error) {
	in.Body = strings.TrimSpace(in.Body)
	in.Pictures = pictureIDs(picturesText(in.Pictures))
	if in.Body == "" && len(in.Pictures) == 0 {
		return in, fmt.Errorf(
			"a message with neither words nor pictures is not a message")
	}
	if strings.TrimSpace(in.At) == "" {
		in.At = now()
	}
	if strings.TrimSpace(in.Origin) == "" {
		in.Origin = OriginLive
	}
	return in, nil
}

func (s *Store) AppendMessage(eventType string, ids EventIDs, payload any,
	in MessageInput) (int64, error) {

	var event int64
	err := s.Tx(func(tx *Store) error {
		if said, err := normalMessage(in); err == nil {
			written, err := tx.insertMessage(said)
			if err != nil {
				return err
			}
			ids.ObservationID = written.ObservationID
		}
		var err error
		event, err = tx.AppendID(eventType, ids, payload)
		return err
	})
	if err != nil {
		return 0, err
	}
	return event, nil
}

func (s *Store) insertMessage(in MessageInput) (Message, error) {
	id, err := s.inserted(
		"INSERT INTO observations (kind, at) VALUES (?, ?)", ObservationMessage, in.At)
	if err != nil {
		return Message{}, err
	}
	if _, err := s.q.Exec(
		`INSERT INTO messages
		   (observation_id, channel, author, body, pictures, at, task_id, origin)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		id, in.Channel, in.Author, in.Body, picturesText(in.Pictures),
		in.At, in.TaskID, in.Origin); err != nil {
		return Message{}, err
	}

	if _, err := s.q.Exec("INSERT INTO messages_fts(rowid, body) VALUES (?, ?)", id, in.Body); err != nil {
		return Message{}, err
	}
	return Message{
		ObservationID: id, Channel: in.Channel, Author: in.Author, Body: in.Body,
		Pictures: in.Pictures, At: in.At, TaskID: in.TaskID, Origin: in.Origin,
	}, nil
}

const messageColumns = `observation_id, channel, author, body, pictures, at, task_id, origin`

func (s *Store) Messages(taskID string, limit int) ([]Message, error) {
	query := "SELECT " + messageColumns + " FROM messages"
	args := []any{}
	if taskID = strings.TrimSpace(taskID); taskID != "" {
		query += " WHERE task_id = ?"
		args = append(args, taskID)
	}
	query += " ORDER BY observation_id"
	if limit > 0 {
		query += " LIMIT ?"
		args = append(args, limit)
	}
	rows, err := s.q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	found, err := scanMessages(rows, false)
	if err != nil {
		return nil, err
	}
	return s.withoutDoubledMessages(found)
}

func (s *Store) SearchMessages(words []string, limit int) ([]Message, error) {
	match := matchExpression(words)
	if match == "" {
		return nil, nil
	}
	if limit <= 0 || limit > TranscriptCandidates {
		limit = TranscriptCandidates
	}
	rows, err := s.q.Query(messageSearch, match, limit)
	if err != nil {
		return nil, err
	}
	found, err := scanMessages(rows, true)
	if err != nil {
		return nil, err
	}
	return s.withoutDoubledMessages(found)
}

const messageSearch = `SELECT m.observation_id, m.channel, m.author, m.body, m.pictures, m.at,
		        m.task_id, m.origin, bm25(messages_fts)
		 FROM messages_fts
		 JOIN messages m ON m.observation_id = messages_fts.rowid
		 WHERE messages_fts MATCH ?
		 ORDER BY bm25(messages_fts), m.observation_id LIMIT ?`

func scanMessages(rows *sql.Rows, withScore bool) ([]Message, error) {
	defer rows.Close()
	out := []Message{}
	for rows.Next() {
		var m Message
		var pictures string
		fields := []any{
			&m.ObservationID, &m.Channel, &m.Author, &m.Body, &pictures,
			&m.At, &m.TaskID, &m.Origin,
		}
		if withScore {
			fields = append(fields, &m.score)
		}
		if err := rows.Scan(fields...); err != nil {
			return nil, err
		}
		m.Pictures = pictureIDs(pictures)
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) MessageCount() (int, error) {
	var n int
	err := s.q.QueryRow("SELECT count(*) FROM messages").Scan(&n)
	return n, err
}

const MessagesBuilt = "messages_built"

const MessagesVersion = "2"

type MessagesBackfilled struct {
	Lines   int `json:"lines"`
	Rows    int `json:"rows"`
	Skipped int `json:"skipped"`
}

func (m MessagesBackfilled) String() string {
	return fmt.Sprintf("%d lines, %d rows, %d skipped", m.Lines, m.Rows, m.Skipped)
}

func (s *Store) BackfillMessages() (MessagesBackfilled, error) {
	var done MessagesBackfilled
	found, lines, err := s.saidInTranscripts()
	if err != nil {
		return done, err
	}
	done.Lines = lines
	err = s.Tx(func(tx *Store) error {
		if err := tx.dropBackfilledMessages(); err != nil {
			return err
		}
		for _, one := range found {
			if one.skipped {
				done.Skipped++
				continue
			}
			if _, err := tx.insertMessage(one.MessageInput); err != nil {
				return err
			}
			done.Rows++
		}
		return nil
	})
	if err != nil {
		return done, err
	}

	if _, err := s.q.Exec("INSERT INTO messages_fts(messages_fts) VALUES('rebuild')"); err != nil {
		return done, err
	}
	return done, s.SetSetting(MessagesBuilt, MessagesVersion+" "+now())
}

func (s *Store) backfillMessages() error {
	done, _, err := s.Setting(MessagesBuilt)
	if err != nil {
		return err
	}
	if version, _, found := strings.Cut(strings.TrimSpace(done), " "); found &&
		version == MessagesVersion {
		return nil
	}
	_, err = s.BackfillMessages()
	return err
}

func (s *Store) dropBackfilledMessages() error {
	if _, err := s.q.Exec(
		`DELETE FROM observations WHERE id IN
		   (SELECT observation_id FROM messages WHERE origin = ?)`,
		OriginBackfill); err != nil {
		return err
	}

	_, err := s.q.Exec("DELETE FROM messages WHERE origin = ?", OriginBackfill)
	return err
}

type backfilled struct {
	MessageInput
	skipped bool
}

const tellTool = "tell"

const tellToolOld = "write_to_owner"

const messageBlock = "message"

func (s *Store) saidInTranscripts() ([]backfilled, int, error) {

	rows, err := s.q.Query(
		`SELECT task_id, at, kind, tool, text FROM transcript_lines
		 WHERE (kind = ? OR (kind = ? AND tool IN (?, ?)))
		   AND (log LIKE 'channel/%' OR log LIKE 'tasks/%')
		 ORDER BY id`, turnlog.KindItem, turnlog.KindTool, tellTool, tellToolOld)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out, lines := []backfilled{}, 0
	for rows.Next() {
		var taskID, at, kind, tool, text string
		if err := rows.Scan(&taskID, &at, &kind, &tool, &text); err != nil {
			return nil, lines, err
		}
		lines++
		if kind == turnlog.KindItem {
			out = append(out, heardIn(taskID, at, text)...)
			continue
		}
		out = append(out, toldIn(taskID, at, text)...)
	}
	return out, lines, rows.Err()
}

func heardIn(taskID, at, text string) []backfilled {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "<"+messageBlock) {
		return nil
	}
	open := strings.Index(text, ">")
	if open < 0 {
		return []backfilled{{skipped: true}}
	}
	shut := strings.Index(text, "</"+messageBlock+">")
	if shut < 0 || shut < open {
		return []backfilled{{skipped: true}}
	}
	body := strings.TrimSpace(text[open+1 : shut])
	if body == "" {
		return []backfilled{{skipped: true}}
	}
	if taskID == "" {

		taskID = underTask(text[shut:])
	}
	return []backfilled{{MessageInput: MessageInput{
		Author: AuthorOwner, Body: body, At: at, TaskID: taskID,
		Origin: OriginBackfill,
	}}}
}

func underTask(text string) string {
	const opens = `<under task="`
	at := strings.Index(text, opens)
	if at < 0 {
		return ""
	}
	rest := text[at+len(opens):]
	shut := strings.Index(rest, `"`)
	if shut < 0 {
		return ""
	}
	return rest[:shut]
}

func toldIn(taskID, at, text string) []backfilled {
	open := strings.Index(text, "{")
	if open < 0 {
		return []backfilled{{skipped: true}}
	}
	var call struct {
		Messages []struct {
			Text string `json:"text"`
		} `json:"messages"`
	}
	decoder := json.NewDecoder(strings.NewReader(text[open:]))
	if err := decoder.Decode(&call); err != nil {
		return []backfilled{{skipped: true}}
	}
	out := []backfilled{}
	for _, one := range call.Messages {
		if body := strings.TrimSpace(one.Text); body != "" {
			out = append(out, backfilled{MessageInput: MessageInput{
				Author: AuthorAgent, Body: body, At: at, TaskID: taskID,
				Origin: OriginBackfill,
			}})
		}
	}
	if len(out) == 0 {
		return []backfilled{{skipped: true}}
	}
	return out
}
