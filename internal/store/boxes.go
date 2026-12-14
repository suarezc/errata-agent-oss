package store

import (
	"crypto/subtle"
	"database/sql"
	"fmt"
	"strings"
)

type BoxState string

const (
	BoxMinting BoxState = "minting"

	BoxReady BoxState = "ready"

	BoxLeased BoxState = "leased"

	BoxDestroying BoxState = "destroying"

	BoxGone BoxState = "gone"
)

type Box struct {
	VMID int `json:"vmid"`

	Name  string   `json:"name"`
	Nonce string   `json:"-"`
	State BoxState `json:"state"`

	Address string `json:"address,omitempty"`

	TaskID string `json:"taskId,omitempty"`
	StepID string `json:"stepId,omitempty"`

	Channel string `json:"channel,omitempty"`

	Born     string `json:"born"`
	ReadyAt  string `json:"readyAt,omitempty"`
	LeasedAt string `json:"leasedAt,omitempty"`
	Died     string `json:"died,omitempty"`

	Note string `json:"note,omitempty"`
}

const boxColumns = "vmid, name, nonce, state, address, task_id, step_id, " +
	"channel, born, ready_at, leased_at, died, note"

func scanBox(sc interface{ Scan(...any) error }) (Box, error) {
	var b Box
	var task, step, ready, leased, died *string
	err := sc.Scan(&b.VMID, &b.Name, &b.Nonce, &b.State, &b.Address, &task, &step,
		&b.Channel, &b.Born, &ready, &leased, &died, &b.Note)
	b.TaskID, b.StepID = text(task), text(step)
	b.ReadyAt, b.LeasedAt, b.Died = text(ready), text(leased), text(died)
	return b, err
}

func text(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

const BoxCredential = "box"

func (s *Store) MintBox(vmid int, name, nonce, execToken string) (Box, error) {
	if vmid <= 0 {
		return Box{}, fmt.Errorf("%d is not a vmid", vmid)
	}
	name, nonce = strings.TrimSpace(name), strings.TrimSpace(nonce)
	if name == "" || nonce == "" {
		return Box{}, fmt.Errorf("a box needs a name and a nonce")
	}

	b := Box{VMID: vmid, Name: name, Nonce: nonce, State: BoxMinting, Born: now()}
	err := s.Tx(func(tx *Store) error {
		if _, err := tx.q.Exec(`INSERT INTO boxes (`+boxColumns+`)
			VALUES (?, ?, ?, ?, '', NULL, NULL, '', ?, NULL, NULL, NULL, '')`,
			b.VMID, b.Name, b.Nonce, b.State, b.Born); err != nil {
			return err
		}
		return tx.putBoxExecToken(b.Name, execToken)
	})
	return b, err
}

func (s *Store) putBoxExecToken(name, token string) error {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil
	}
	id, err := s.nextID(seqCredential)
	if err != nil {
		return err
	}
	if token, err = s.seal("credentials", id, token); err != nil {
		return err
	}
	_, err = s.q.Exec(`INSERT INTO credentials (id, integration, label, secret, created_at)
		VALUES (?, ?, ?, ?, ?)`, id, BoxCredential, name, token, now())
	return err
}

func (s *Store) BoxExecToken(name string) (string, error) {
	var id, secret string
	err := s.q.QueryRow(`SELECT id, secret FROM credentials
		WHERE integration = ? AND label = ? ORDER BY created_at DESC, id DESC LIMIT 1`,
		BoxCredential, strings.TrimSpace(name)).Scan(&id, &secret)
	if err == sql.ErrNoRows {
		return "", notFound("box %q has no exec token", name)
	}
	if err != nil {
		return "", err
	}
	return s.unseal("credentials", id, secret)
}

func (s *Store) BoxReady(name, nonce, address string) (Box, bool, error) {
	name, nonce = strings.TrimSpace(name), strings.TrimSpace(nonce)
	row := s.q.QueryRow(`SELECT `+boxColumns+` FROM boxes WHERE name = ?`, name)
	b, err := scanBox(row)
	if err != nil {
		return Box{}, false, notFound("no box called %q", name)
	}
	if subtle.ConstantTimeCompare([]byte(b.Nonce), []byte(nonce)) != 1 {
		return Box{}, false, notFound("no box called %q", name)
	}
	switch b.State {
	case BoxReady, BoxLeased:
		return b, false, nil
	case BoxMinting:
	default:
		return Box{}, false, fmt.Errorf("box %d is %s, so it is not announcing itself",
			b.VMID, b.State)
	}
	b.State, b.ReadyAt, b.Address = BoxReady, now(), strings.TrimSpace(address)
	result, err := s.q.Exec(`UPDATE boxes SET state = ?, ready_at = ?, address = ?
		WHERE vmid = ? AND state = ?`,
		b.State, b.ReadyAt, b.Address, b.VMID, BoxMinting)
	if err != nil {
		return Box{}, false, err
	}
	n, err := result.RowsAffected()
	return b, n == 1, err
}

// The server dials with the newest token, so the token filed here replaces the
// one the box lost when it booted.
func (s *Store) RearmBox(name, token string) error {
	if strings.TrimSpace(token) == "" {
		return fmt.Errorf("a box is rearmed with a token")
	}
	return s.Tx(func(tx *Store) error {
		var state BoxState
		err := tx.q.QueryRow(`SELECT state FROM boxes WHERE name = ?`,
			strings.TrimSpace(name)).Scan(&state)
		if err == sql.ErrNoRows {
			return notFound("no box called %q", name)
		} else if err != nil {
			return err
		}
		if state != BoxReady && state != BoxLeased {
			return fmt.Errorf("box %q is %s, so it is not rearmed", name, state)
		}
		return tx.putBoxExecToken(strings.TrimSpace(name), token)
	})
}

func (s *Store) LeaseBox(taskID, stepID string) (Box, bool, error) {
	return s.LeaseBoxTo("", taskID, stepID)
}

func (s *Store) LeaseBoxTo(channel, taskID, stepID string) (Box, bool, error) {
	var leased Box
	taken := false
	err := s.Tx(func(tx *Store) error {
		row := tx.q.QueryRow(`SELECT `+boxColumns+` FROM boxes
			WHERE state = ? ORDER BY ready_at, vmid LIMIT 1`, BoxReady)
		b, err := scanBox(row)
		if err != nil {
			return nil
		}
		b.State, b.LeasedAt = BoxLeased, now()
		b.TaskID, b.StepID = strings.TrimSpace(taskID), strings.TrimSpace(stepID)
		b.Channel = strings.TrimSpace(channel)
		result, err := tx.q.Exec(`UPDATE boxes SET state = ?, task_id = ?, step_id = ?,
			channel = ?, leased_at = ? WHERE vmid = ? AND state = ?`,
			b.State, b.TaskID, b.StepID, b.Channel, b.LeasedAt, b.VMID, BoxReady)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		leased, taken = b, n == 1
		return nil
	})
	return leased, taken, err
}

func (s *Store) BoxOfChannel(channel string) (Box, bool, error) {
	channel = strings.TrimSpace(channel)
	if channel == "" {
		return Box{}, false, nil
	}
	row := s.q.QueryRow(`SELECT `+boxColumns+` FROM boxes
		WHERE channel = ? AND state = ? ORDER BY leased_at DESC, id DESC LIMIT 1`,
		channel, BoxLeased)
	b, err := scanBox(row)
	if err != nil {
		return Box{}, false, nil
	}
	return b, true, nil
}

func (s *Store) ReleasingBox(vmid int, why string) (bool, error) {
	result, err := s.q.Exec(`UPDATE boxes SET state = ?, note = ?
		WHERE vmid = ? AND state NOT IN (?, ?)`,
		BoxDestroying, strings.TrimSpace(why), vmid, BoxDestroying, BoxGone)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

func (s *Store) BuryBox(vmid int, why string) error {
	_, err := s.q.Exec(`UPDATE boxes SET state = ?, died = COALESCE(died, ?), note = ?
		WHERE vmid = ? AND state != ?`, BoxGone, now(), strings.TrimSpace(why), vmid, BoxGone)
	return err
}

func (s *Store) GetBox(vmid int) (Box, error) {
	row := s.q.QueryRow(`SELECT `+boxColumns+` FROM boxes
		WHERE vmid = ? ORDER BY id DESC LIMIT 1`, vmid)
	b, err := scanBox(row)
	if err != nil {
		return Box{}, notFound("no box %d", vmid)
	}
	return b, nil
}

func (s *Store) BoxesIn(states ...BoxState) ([]Box, error) {
	query := `SELECT ` + boxColumns + ` FROM boxes`
	args := []any{}
	if len(states) > 0 {
		marks := make([]string, len(states))
		for i, state := range states {
			marks[i] = "?"
			args = append(args, state)
		}
		query += ` WHERE state IN (` + strings.Join(marks, ", ") + `)`
	}
	rows, err := s.q.Query(query+` ORDER BY vmid, id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	boxes := []Box{}
	for rows.Next() {
		b, err := scanBox(rows)
		if err != nil {
			return nil, err
		}
		boxes = append(boxes, b)
	}
	return boxes, rows.Err()
}

func (s *Store) LiveBoxes() ([]Box, error) {
	return s.BoxesIn(BoxMinting, BoxReady, BoxLeased, BoxDestroying)
}
