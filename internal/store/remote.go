package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// RemoteServer is a remote MCP server as this agent holds it. Access and
// Refresh are secrets: they go to that server's endpoints and nowhere else.
type RemoteServer struct {
	URL         string
	Name        string
	Resource    string
	Issuer      string
	TokenURL    string
	ClientID    string
	Scopes      []string
	Access      string
	Refresh     string
	ExpiresAt   string
	SignedInAt  string
	SignedOutAt string
	CreatedAt   string
}

// SignedIn reports whether the server holds a token to call with.
func (r RemoteServer) SignedIn() bool { return r.Access != "" || r.Refresh != "" }

const remoteColumns = `url, name, resource, issuer, token_url, client_id, scopes, access_token,
	refresh_token, expires_at, signed_in_at, signed_out_at, created_at`

func (s *Store) scanRemote(sc interface{ Scan(...any) error }) (RemoteServer, error) {
	var r RemoteServer
	var scopes string
	err := sc.Scan(&r.URL, &r.Name, &r.Resource, &r.Issuer, &r.TokenURL, &r.ClientID, &scopes, &r.Access,
		&r.Refresh, &r.ExpiresAt, &r.SignedInAt, &r.SignedOutAt, &r.CreatedAt)
	r.Scopes = strings.Fields(scopes)
	if err != nil {
		return r, err
	}
	if r.Access, err = s.unseal("remote_servers", r.URL, r.Access); err != nil {
		return r, err
	}
	r.Refresh, err = s.unseal("remote_servers", r.URL, r.Refresh)
	return r, err
}

// RemoteServerAt returns the server held under its endpoint.
func (s *Store) RemoteServerAt(url string) (RemoteServer, bool, error) {
	r, err := s.scanRemote(s.q.QueryRow(`SELECT `+remoteColumns+` FROM remote_servers WHERE url = ?`, url))
	if errors.Is(err, sql.ErrNoRows) {
		return RemoteServer{}, false, nil
	}
	return r, err == nil, err
}

// RemoteServers lists every server held, oldest first.
func (s *Store) RemoteServers() ([]RemoteServer, error) {
	rows, err := s.q.Query(`SELECT ` + remoteColumns + ` FROM remote_servers ORDER BY created_at, url`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RemoteServer{}
	for rows.Next() {
		r, err := s.scanRemote(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) sealTokens(url, access, refresh string) (string, string, error) {
	access, err := s.seal("remote_servers", url, access)
	if err != nil {
		return "", "", err
	}
	refresh, err = s.seal("remote_servers", url, refresh)
	return access, refresh, err
}

// SignInRemote keeps a sign-in's tokens for the server, replacing any held.
func (s *Store) SignInRemote(r RemoteServer) error {
	at := now()
	access, refresh, err := s.sealTokens(r.URL, r.Access, r.Refresh)
	if err != nil {
		return err
	}
	_, err = s.q.Exec(`INSERT INTO remote_servers (`+remoteColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', ?)
		ON CONFLICT (url) DO UPDATE SET name = excluded.name, resource = excluded.resource,
		issuer = excluded.issuer, token_url = excluded.token_url, client_id = excluded.client_id,
		scopes = excluded.scopes, access_token = excluded.access_token,
		refresh_token = excluded.refresh_token, expires_at = excluded.expires_at,
		signed_in_at = excluded.signed_in_at, signed_out_at = ''`,
		r.URL, r.Name, r.Resource, r.Issuer, r.TokenURL, r.ClientID, strings.Join(r.Scopes, " "), access,
		refresh, r.ExpiresAt, at, at)
	return err
}

// RefreshRemote replaces the server's tokens after a refresh. An empty
// refresh token keeps the one held.
func (s *Store) RefreshRemote(url, access, refresh, expires string, scopes []string) error {
	access, refresh, err := s.sealTokens(url, access, refresh)
	if err != nil {
		return err
	}
	query := `UPDATE remote_servers SET access_token = ?, expires_at = ?`
	args := []any{access, expires}
	if refresh != "" {
		query += `, refresh_token = ?`
		args = append(args, refresh)
	}
	if len(scopes) > 0 {
		query += `, scopes = ?`
		args = append(args, strings.Join(scopes, " "))
	}
	_, err = s.q.Exec(query+` WHERE url = ?`, append(args, url)...)
	return err
}

// SignOutRemote drops the server's tokens and keeps when that happened.
func (s *Store) SignOutRemote(url string) error {
	_, err := s.q.Exec(`UPDATE remote_servers SET access_token = '', refresh_token = '', expires_at = '',
		signed_out_at = ? WHERE url = ?`, now(), url)
	return err
}

// RemoteSignin is one sign-in started and not yet finished: what the
// redirect's state names.
type RemoteSignin struct {
	State, Server, Verifier, Issuer string
	IssRequired                     bool
	TokenURL, Resource, ClientID    string
	Redirect, Name, TaskID, StepID  string
	ExpiresAt                       string
}

// KeepRemoteSignin keeps a sign-in until it expires or its redirect arrives.
func (s *Store) KeepRemoteSignin(r RemoteSignin) error {
	_, _ = s.q.Exec(`DELETE FROM remote_signins WHERE expires_at < ?`, now())
	required := 0
	if r.IssRequired {
		required = 1
	}
	_, err := s.q.Exec(`INSERT INTO remote_signins (state, server, verifier, issuer, iss_required, token_url,
		resource, client_id, redirect, name, task_id, step_id, expires_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, r.State, r.Server, r.Verifier, r.Issuer, required,
		r.TokenURL, r.Resource, r.ClientID, r.Redirect, r.Name, r.TaskID, r.StepID, r.ExpiresAt)
	return err
}

// TakeRemoteSignin returns the unexpired sign-in a state names and deletes
// it, so a redirect is answered once.
func (s *Store) TakeRemoteSignin(state string, at time.Time) (RemoteSignin, bool, error) {
	var r RemoteSignin
	required := 0
	err := s.q.QueryRow(`SELECT state, server, verifier, issuer, iss_required, token_url, resource, client_id,
		redirect, name, task_id, step_id, expires_at FROM remote_signins WHERE state = ?`, state).
		Scan(&r.State, &r.Server, &r.Verifier, &r.Issuer, &required, &r.TokenURL, &r.Resource, &r.ClientID,
			&r.Redirect, &r.Name, &r.TaskID, &r.StepID, &r.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) || state == "" {
		return RemoteSignin{}, false, nil
	}
	if err != nil {
		return RemoteSignin{}, false, err
	}
	r.IssRequired = required != 0
	res, err := s.q.Exec(`DELETE FROM remote_signins WHERE state = ?`, state)
	if err != nil {
		return RemoteSignin{}, false, err
	}
	if n, _ := res.RowsAffected(); n != 1 || r.ExpiresAt < Stamp(at) {
		return RemoteSignin{}, false, nil
	}
	return r, true, nil
}

// KeepRemoteInput keeps the requestState a server gave a call, by the call's
// tool and arguments.
func (s *Store) KeepRemoteInput(server, call string, keys []string, state string) error {
	_, err := s.q.Exec(`INSERT INTO remote_inputs (server, call, keys, state, created_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (server, call) DO UPDATE SET keys = excluded.keys, state = excluded.state,
		created_at = excluded.created_at`, server, call, strings.Join(keys, " "), state, now())
	return err
}

// RemoteInput returns the input keys and requestState kept for a call.
func (s *Store) RemoteInput(server, call string) ([]string, string, bool) {
	var keys, state string
	if err := s.q.QueryRow(`SELECT keys, state FROM remote_inputs WHERE server = ? AND call = ?`, server, call).
		Scan(&keys, &state); err != nil {
		return nil, "", false
	}
	return strings.Fields(keys), state, true
}

// EndRemoteInput forgets a call's kept input.
func (s *Store) EndRemoteInput(server, call string) {
	_, _ = s.q.Exec(`DELETE FROM remote_inputs WHERE server = ? AND call = ?`, server, call)
}
