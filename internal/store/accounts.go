package store

import (
	"database/sql"
	"errors"
	"net/url"
	"slices"
	"strings"

	"golang.org/x/net/publicsuffix"
)

const accountColumns = "id, name, host, also, username, created_at"

func scanAccount(sc interface{ Scan(...any) error }) (Account, error) {
	var a Account
	var also string
	err := sc.Scan(&a.ID, &a.Name, &a.Host, &also, &a.Username, &a.CreatedAt)
	a.Also = splitAlso(also)
	return a, err
}

type Account struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Host      string   `json:"host"`
	Also      []string `json:"also,omitempty"`
	Username  string   `json:"username"`
	CreatedAt string   `json:"createdAt"`
}

// SiteHost is the host a site is written as, whether it comes as a host or as a URL:
// "https://www.Accounts.Google.com:443/v3/signin" is "accounts.google.com".
func SiteHost(site string) string {
	raw := strings.TrimSpace(site)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "//") {
		raw = "//" + raw
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	host := strings.Trim(strings.ToLower(parsed.Hostname()), ".")
	return strings.TrimPrefix(host, "www.")
}

// LoginSite is the registered domain a login belongs to, read from the public suffix
// list: mail.google.com, console.cloud.google.com and accounts.google.com are google.com.
func LoginSite(site string) string {
	host := SiteHost(site)
	if domain, err := publicsuffix.EffectiveTLDPlusOne(host); err == nil {
		return domain
	}
	return host
}

// The server reads its own API credentials from accounts by these names
// (internal/channel/whatsapp, internal/google). They are the operator's, so the
// vault neither lists nor types them.
const (
	IntegrationTwilio      = "api.twilio.com"
	IntegrationGoogle      = "www.googleapis.com"
	IntegrationGoogleOwner = "www.googleapis.com/owner"
)

func IsIntegration(name string) bool {
	switch strings.TrimSpace(name) {
	case IntegrationTwilio, IntegrationGoogle, IntegrationGoogleOwner:
		return true
	}
	return false
}

// AccountName is the name a login gets when nobody names it.
func AccountName(host, username string) string {
	host, username = strings.TrimSpace(host), strings.TrimSpace(username)
	if username == "" {
		return host
	}
	return host + " (" + username + ")"
}

// SetNamedAccount files a login under its name; a name already on file is that login,
// rewritten.
func (s *Store) SetNamedAccount(name, host, username, secret string) (Account, error) {
	name, host = strings.TrimSpace(name), SiteHost(host)
	if name == "" {
		return Account{}, errors.New("an account needs a name")
	}
	if host == "" {
		return Account{}, errors.New("an account needs a site to belong to")
	}
	if strings.TrimSpace(secret) == "" {
		return Account{}, errors.New("an account needs a secret")
	}
	var id string
	err := s.q.QueryRow(`SELECT id FROM accounts WHERE name = ?
		 ORDER BY created_at DESC, id DESC LIMIT 1`, name).Scan(&id)
	if err == sql.ErrNoRows {
		if id, err = s.nextID(seqCredential); err != nil {
			return Account{}, err
		}
		if secret, err = s.seal("accounts", id, secret); err != nil {
			return Account{}, err
		}
		a := Account{ID: id, Name: name, Host: host, Username: username, CreatedAt: now()}
		_, err = s.q.Exec(
			`INSERT INTO accounts (id, name, host, username, secret, created_at)
			 VALUES (?, ?, ?, ?, ?, ?)`,
			a.ID, a.Name, a.Host, a.Username, secret, a.CreatedAt)
		return a, err
	}
	if err != nil {
		return Account{}, err
	}
	if secret, err = s.seal("accounts", id, secret); err != nil {
		return Account{}, err
	}
	a := Account{ID: id, Name: name, Host: host, Username: username, CreatedAt: now()}
	_, err = s.q.Exec(`UPDATE accounts SET host = ?, username = ?, secret = ?, created_at = ?
		 WHERE id = ?`, host, username, secret, a.CreatedAt, id)
	return a, err
}

// NamedLogin reads a login by its name, or by its id.
func (s *Store) NamedLogin(name string) (Login, bool, error) {
	name = strings.TrimSpace(name)
	var login Login
	var also string
	err := s.q.QueryRow(
		`SELECT id, name, host, also, username, secret, created_at FROM accounts
		 WHERE name = ? OR id = ? ORDER BY created_at DESC, id DESC LIMIT 1`, name, name).
		Scan(&login.ID, &login.Name, &login.Host, &also, &login.Username, &login.Password,
			&login.CreatedAt)
	if err == sql.ErrNoRows {
		return Login{}, false, nil
	}
	if err != nil {
		return Login{}, false, err
	}
	if login.Password, err = s.unseal("accounts", login.ID, login.Password); err != nil {
		return Login{}, false, err
	}
	login.Also = splitAlso(also)
	return login, true, nil
}

// AllowLoginOn adds the host the owner approved a login to fill on. It keeps the host, not
// its registered domain, because one domain can serve many tenants (any.auth0.com).
func (s *Store) AllowLoginOn(name, site string) (Login, error) {
	login, found, err := s.NamedLogin(name)
	if err != nil {
		return Login{}, err
	}
	if !found {
		return Login{}, notFound("no login is on file as %s", name)
	}
	host := SiteHost(site)
	if host == "" {
		return Login{}, errors.New("a login needs a site to fill on")
	}
	if login.FillsOn(host) {
		return login, nil
	}
	login.Also = append(login.Also, host)
	return login, s.SetLoginAlso(login.ID, login.Also)
}

func (l Login) FillsOn(host string) bool { return FillsOn(l.Host, l.Also, host) }

// FillsOn says whether a secret kept for site fills on a page at host: anywhere under
// site's registered domain, or on a host in also, which the owner approved.
func FillsOn(site string, also []string, host string) bool {
	host = SiteHost(host)
	if host == "" {
		return false
	}
	if own := LoginSite(site); own != "" && LoginSite(host) == own {
		return true
	}
	return slices.Contains(also, host)
}

func SplitSites(sites string) []string { return splitAlso(sites) }

func splitAlso(also string) []string {
	out := []string{}
	for _, domain := range strings.Split(also, ",") {
		if domain = strings.TrimSpace(domain); domain != "" {
			out = append(out, domain)
		}
	}
	return out
}

func (s *Store) nameAccounts() error {
	if _, err := s.db.Exec(`UPDATE accounts SET name = CASE WHEN TRIM(username) = '' THEN host
		ELSE host || ' (' || TRIM(username) || ')' END WHERE name = ''`); err != nil {
		return err
	}
	return s.siteAccounts()
}

// SetLoginAlso replaces the other hosts a login fills on.
func (s *Store) SetLoginAlso(id string, sites []string) error {
	_, err := s.q.Exec(`UPDATE accounts SET also = ? WHERE id = ?`,
		strings.Join(sites, ","), strings.TrimSpace(id))
	return err
}

// siteAccounts rewrites each stored site to the host SiteHost reads from it.
func (s *Store) siteAccounts() error {
	rows, err := s.db.Query(`SELECT id, host FROM accounts`)
	if err != nil {
		return err
	}
	moved := map[string]string{}
	for rows.Next() {
		var id, host string
		if err := rows.Scan(&id, &host); err != nil {
			rows.Close()
			return err
		}
		if site := SiteHost(host); site != "" && site != host {
			moved[id] = site
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for id, site := range moved {
		if _, err := s.db.Exec(`UPDATE accounts SET host = ? WHERE id = ?`, site, id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ListAccounts() ([]Account, error) {
	rows, err := s.q.Query("SELECT " + accountColumns +
		" FROM accounts ORDER BY created_at ASC, id ASC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Account{}
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

type Login struct {
	ID   string
	Name string
	Host string
	// Also holds the other hosts the owner approved this login to fill on.
	Also      []string
	Username  string
	Password  string
	CreatedAt string
}

func (s *Store) DeleteAccount(id string) (Account, error) {
	account, err := scanAccount(s.q.QueryRow(
		"SELECT "+accountColumns+" FROM accounts WHERE id = ?", strings.TrimSpace(id)))
	if err == sql.ErrNoRows {
		return Account{}, notFound("account not found: %s", id)
	}
	if err != nil {
		return Account{}, err
	}
	if _, err := s.q.Exec("DELETE FROM accounts WHERE id = ?", account.ID); err != nil {
		return Account{}, err
	}
	return account, nil
}
