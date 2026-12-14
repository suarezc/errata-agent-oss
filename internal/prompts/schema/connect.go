package schema

import (
	"encoding/json"
	"strings"
)

const GoogleConnectTool = "google_connect"

type GoogleConnectArgs struct {
	As     string   `json:"as" enum:"owner|agent" desc:"Whose Google account: owner for the owner's own account, agent for this agent's own account."`
	Scopes []string `json:"scopes" enum:"calendar|gmail" desc:"What the account allows: calendar to read events and add them, gmail to read mail and send it."`
	Why    string   `json:"why" desc:"One line the owner reads first, in your own words: what the connection is for."`
}

var GoogleConnect = Def{
	Name: GoogleConnectTool,
	Text: "Send the owner a link that connects a Google account to this agent. Use it " +
		"when the owner asks for their calendar or their mail to be connected, and " +
		"when a calendar or mail tool answers that the Google sign-in has expired. " +
		"The owner opens the link, signs in to Google, and allows or refuses what " +
		"`scopes` names. The work stops until they answer. It then carries on where " +
		"it left off, with a note that names the account and what it allows, or says " +
		"the owner refused. The link works once. A newer link for the same account " +
		"replaces the older one.",
	Args:   GoogleConnectArgs{},
	Result: GoogleConnectResult{},
	Seats:  Agent | Worker,
}

type GoogleConnectResult struct {
	Status string   `json:"status" enum:"asked|refused" desc:"asked: the owner has the link. refused: no link was sent, for the reason given."`
	Reason string   `json:"reason,omitempty" enum:"bad_arguments|no_client|no_public_address|store_error" desc:"bad_arguments: as or scopes did not read. no_client: this server has no Google OAuth client on file. no_public_address: this server has no address for Google to send the owner back to. store_error: the record did not keep the link."`
	As     string   `json:"as,omitempty" desc:"Whose account the link connects."`
	Scopes []string `json:"scopes,omitempty" desc:"What the link asks Google to allow."`
	Detail string   `json:"detail,omitempty" desc:"The exact error text."`
}

func GoogleConnectCall(args json.RawMessage) GoogleConnectArgs {
	var in GoogleConnectArgs
	_ = json.Unmarshal(args, &in)
	scopes := []string{}
	for _, scope := range in.Scopes {
		if scope = strings.ToLower(strings.TrimSpace(scope)); scope != "" {
			scopes = append(scopes, scope)
		}
	}
	return GoogleConnectArgs{
		As:     strings.ToLower(strings.TrimSpace(in.As)),
		Scopes: scopes,
		Why:    strings.TrimSpace(in.Why),
	}
}
