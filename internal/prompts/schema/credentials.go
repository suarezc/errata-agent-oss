package schema

import (
	"encoding/json"
	"strings"

	"errata-agent/internal/model"
)

const (
	CredentialsStoreTool  = "credentials_store"
	CredentialsDeleteTool = "credentials_delete"
)

type CredentialsStoreArgs struct {
	Name     string   `json:"name" desc:"The name this login goes on file under: its site and what tells it apart from the site's other logins, as \"wanderlog.com (agent login)\" or \"uber.com (Alex)\". A name already on file is that login, and storing under it replaces its username and password."`
	Site     string   `json:"site" null:"" desc:"The site this login signs in to. Null for the page you are on: the site is then its own host. Name it yourself only when the login is for somewhere else."`
	Username string   `json:"username" desc:"The username or email the account signs in with."`
	Password string   `json:"password" desc:"The password, as it was set."`
	Also     []string `json:"also" null:"" desc:"The other hosts this login fills on, as vault_list gives them. Null keeps the ones it has. A list replaces them and may drop hosts. A host the owner has not approved is refused; request_from_owner with also asks the owner to approve one."`
}

type CredentialsDeleteArgs struct {
	Name string `json:"name" desc:"The login's name, exactly as vault_list gives it."`
}

var CredentialsStore = Def{
	Name: CredentialsStoreTool,
	Text: "Put one login on file under a name you give it: an account you have just " +
		"created, or a login the owner gave you. Give it a name with the site in it " +
		"and something that tells it apart from the site's other logins. Leave " +
		"`site` null and the login signs in to the host of the page you are on. A " +
		"call with no page and no `site` is refused. Storing under a name already on " +
		"file replaces that login's username and password, and what was there is " +
		"gone. The login is kept exactly as you give it: a mistyped password is " +
		"stored as the password, and the next sign-in shows it. Once it is on file, " +
		"`vault_list` lists it and `vault_fill` types it on its site. To drop a host " +
		"the login fills on, give `also` the hosts to keep.",
	Args:   CredentialsStoreArgs{},
	Result: CredentialsStoreResult{},
	Seats:  Worker,
	Flags:  NeedsBrowser,
}

var CredentialsDelete = Def{
	Name: CredentialsDeleteTool,
	Text: "Delete one login by its name, as `vault_list` gives it: its username, " +
		"its password and the hosts it fills on. Use it for a login that is no longer " +
		"any good: an account that was closed, a login replaced by one under another " +
		"name, or one the owner told you to drop. The login is gone for good once " +
		"deleted. The record keeps its name and site. When no login has that name, " +
		"the answer is not_found.",
	Args:   CredentialsDeleteArgs{},
	Result: CredentialsDeleteResult{},
	Seats:  Worker,
	Flags:  NeedsBrowser,
}

type CredentialsStoreResult struct {
	Status   string   `json:"status" enum:"ok|refused|error" desc:"ok: the login is on file. refused: nothing was stored, for the reason given. error: the record did not accept the login."`
	Reason   string   `json:"reason,omitempty" enum:"no_site_named|nothing_given|site_not_allowed|name_reserved|store_error" desc:"no_site_named: neither the call nor the open page names the site. nothing_given: the call gave no name or no password. site_not_allowed: also names a host the owner has not approved for this login. name_reserved: the name belongs to a credential the server keeps for itself; nothing was stored."`
	Name     string   `json:"name,omitempty" desc:"The name the login was stored under."`
	Site     string   `json:"site,omitempty" desc:"The site the login signs in to."`
	Also     []string `json:"also,omitempty" desc:"The other sites the login fills on."`
	Username string   `json:"username,omitempty" desc:"The username the login was stored with."`
	Detail   string   `json:"detail,omitempty" desc:"The exact error text."`
}

type CredentialsDeleteResult struct {
	Status string `json:"status" enum:"ok|not_found|refused|error" desc:"ok: the login is deleted. not_found: no login has that name. refused: nothing was deleted, for the reason given. error: the record did not delete it."`
	Reason string `json:"reason,omitempty" enum:"name_reserved" desc:"name_reserved: the name belongs to a credential the server keeps for itself; nothing was deleted."`
	Name   string `json:"name,omitempty" desc:"The deleted login's name."`
	Site   string `json:"site,omitempty" desc:"The site the deleted login signed in to."`
	Detail string `json:"detail,omitempty" desc:"The exact error text."`
}

func CredentialDefs() []model.ToolDef {
	return []model.ToolDef{CredentialsStore.ToolDef(), CredentialsDelete.ToolDef()}
}

func CredentialsCall(args json.RawMessage) CredentialsStoreArgs {
	var in CredentialsStoreArgs
	_ = json.Unmarshal(args, &in)
	return CredentialsStoreArgs{
		Name:     strings.TrimSpace(in.Name),
		Site:     strings.TrimSpace(in.Site),
		Username: strings.TrimSpace(in.Username),
		Password: in.Password,
		Also:     in.Also,
	}
}

func CredentialsDeleteName(args json.RawMessage) string {
	var in CredentialsDeleteArgs
	_ = json.Unmarshal(args, &in)
	return strings.TrimSpace(in.Name)
}
