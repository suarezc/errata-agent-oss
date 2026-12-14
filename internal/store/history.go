package store

import (
	"fmt"
	"strings"
)

const (
	LayerObservation = "observation"
	LayerEvent       = "event"
	LayerTranscript  = "transcript"
)

var historyTriggers = []string{"events_never_updated", "events_never_deleted"}

var timelineSQL = fmt.Sprintf(`
DROP VIEW IF EXISTS timeline;
CREATE VIEW timeline AS
  SELECT o.at AS at, '%[1]s' AS layer, o.id AS id, o.kind AS kind,
         COALESCE(m.task_id, '') AS task_id,
         COALESCE(m.author || ': ' || m.body, '') AS summary
    FROM observations o LEFT JOIN messages m ON m.observation_id = o.id
  UNION ALL
  SELECT e.at, '%[2]s', e.id, e.type, COALESCE(e.task_id, ''), e.payload
    FROM events e WHERE e.type NOT IN ('%[4]s', '%[5]s')
  UNION ALL
  SELECT t.at, '%[3]s', t.id, t.kind, t.task_id,
         CASE WHEN t.tool != '' THEN t.tool || ': ' || t.text ELSE t.text END
    FROM transcript_lines t
  ORDER BY at, layer, id;
`, LayerObservation, LayerEvent, LayerTranscript,
	MessageEvents.Inbound, MessageEvents.Outbound)

const historyTriggerSQL = `
CREATE TRIGGER IF NOT EXISTS events_never_updated BEFORE UPDATE ON events
BEGIN
  SELECT RAISE(ABORT, 'events is append-only: a row is never updated');
END;
CREATE TRIGGER IF NOT EXISTS events_never_deleted BEFORE DELETE ON events
BEGIN
  SELECT RAISE(ABORT, 'events is append-only: a row is never deleted');
END;
`

const HistoryJoined = "history_joined"

const HistoryJoinVersion = "2"

const historyUnguardSQL = `
DROP TRIGGER IF EXISTS events_never_updated;
DROP TRIGGER IF EXISTS events_never_deleted;
`

var joinMessagesSQL = fmt.Sprintf(`
WITH said AS (
  SELECT id, at, type, json_extract(payload, '$.text') AS body
    FROM events
   WHERE type IN ('%[2]s', '%[3]s') AND observation_id IS NULL AND json_valid(payload)
),
unlinked AS (
  SELECT observation_id, at, author, body FROM messages
   WHERE origin = '%[1]s'
     AND observation_id NOT IN
       (SELECT observation_id FROM events WHERE observation_id IS NOT NULL)
),
pairs AS (
  SELECT e.id AS event_id, m.observation_id AS observation_id
    FROM said e
    JOIN unlinked m ON m.body = e.body
     AND ((e.type = '%[2]s' AND m.author = '%[4]s')
       OR (e.type = '%[3]s' AND m.author = '%[5]s'))
   WHERE ABS(CAST(ROUND((julianday(e.at) - julianday(m.at)) * 86400000) AS INTEGER)) <= %[6]d
),
single AS (
  SELECT event_id, observation_id FROM pairs
   WHERE event_id IN (SELECT event_id FROM pairs GROUP BY event_id HAVING COUNT(*) = 1)
     AND observation_id IN
       (SELECT observation_id FROM pairs GROUP BY observation_id HAVING COUNT(*) = 1)
)
UPDATE events
   SET observation_id = (SELECT observation_id FROM single WHERE single.event_id = events.id)
 WHERE id IN (SELECT event_id FROM single)
`, OriginLive, MessageEvents.Inbound, MessageEvents.Outbound, AuthorOwner, AuthorAgent,
	joinWindowMillis)

const joinWindowMillis = 1000

func (s *Store) joinHistory() error {
	if _, err := s.db.Exec(`ALTER TABLE events ADD COLUMN observation_id INTEGER`); err != nil &&
		!strings.Contains(err.Error(), "duplicate column name") {
		return err
	}
	if _, err := s.db.Exec(
		`CREATE INDEX IF NOT EXISTS events_observation ON events(observation_id)`); err != nil {
		return err
	}
	if _, err := s.db.Exec(timelineSQL); err != nil {
		return err
	}
	held, err := s.historyGuarded()
	if err != nil {
		return err
	}
	joined, _, err := s.Setting(HistoryJoined)
	if err != nil {
		return err
	}
	if version, _, _ := strings.Cut(strings.TrimSpace(joined), " "); held &&
		version == HistoryJoinVersion {
		return nil
	}
	return s.Tx(func(tx *Store) error {
		for _, statement := range []string{historyUnguardSQL, joinMessagesSQL, historyTriggerSQL} {
			if _, err := tx.q.Exec(statement); err != nil {
				return err
			}
		}
		return tx.SetSetting(HistoryJoined, HistoryJoinVersion+" "+now())
	})
}

func (s *Store) historyGuarded() (bool, error) {
	var n int
	err := s.q.QueryRow(
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'trigger' AND name IN (?, ?)`,
		historyTriggers[0], historyTriggers[1]).Scan(&n)
	return n == len(historyTriggers), err
}
