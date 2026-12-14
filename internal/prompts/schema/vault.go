package schema

import (
	"encoding/json"
	"strings"

	"errata-agent/internal/model"
	"errata-agent/internal/vault"
)

const (
	VaultListTool = "vault_list"

	RequestFromOwnerTool = "request_from_owner"

	VaultFillTool = "vault_fill"
)

type VaultListArgs struct{}

type RequestArgs struct {
	Kind     string   `json:"kind" desc:"What sort of thing this is."`
	Name     string   `json:"name" null:"" desc:"Which one, as vault_list names it: a login's name, a card's last four digits, an address's label, a secret's name. For a new login, the name it goes on file under: its site and what tells it apart from the site's other logins, as \"uber.com (Alex)\". For a new secret, what it is, as \"TSA Known Traveler Number\". Null when the owner is being asked for a new card, address or phone, or when show is set and they asked about no one thing."`
	Site     string   `json:"site" null:"" desc:"For a login or a secret, the site it fills on. Null for the page you are on. The owner is not asked for it."`
	Username string   `json:"username" null:"" desc:"For a login, the username when you already have it. It goes on file with the password the owner sends, and the owner is not asked for it. Null when the owner is asked for the username."`
	Also     string   `json:"also" null:"" desc:"For a login or a secret on file, one more host it fills on once the owner says yes, such as gmail.com for a Google login. The owner's form shows them that host. Null for none."`
	Fields   []string `json:"fields" desc:"The fields you need from the owner: the ones the page asks for that you do not already have."`
	Why      string   `json:"why" desc:"One line the owner reads first, in your own words: what is needed and what the page wants it for. \"Hostelworld needs the security code for the Visa ending 0042 to reach the review page.\""`
	Show     bool     `json:"show" desc:"True where the owner asked to read something of theirs that is already on file, such as a password. The link they get carries everything on file. False where you are asking them for something you do not have."`
}

type VaultFillArgs struct {
	Kind  string `json:"kind" desc:"What sort of thing to type."`
	Name  string `json:"name" desc:"Which one, exactly as vault_list names it: a login's name, a card's last four digits, an address's label, a secret's name."`
	Field string `json:"field" desc:"The one field to type."`
	Label string `json:"label" desc:"The field's label on the page: \"Email\", \"Password\", \"Card number\". Empty when the field has none and you are giving its address instead."`
	At    string `json:"at" null:"" desc:"an address"`
}

var VaultList = Def{
	Name: VaultListTool,
	Text: "List what the owner has on file for you to type into a page: logins, " +
		"cards, addresses, phone numbers and secrets, one line each, by kind and " +
		"name. A login's line gives its username. A login's line and a secret's line " +
		"end with the sites it fills on. A site can have several logins, and their " +
		"names and usernames tell them apart. Read this list before you sign in " +
		"anywhere, before you store a login, and before you ask the owner for " +
		"anything. Type an item into a field with `vault_fill`, which takes the kind " +
		"and name this list gives. The list shows names, a card's last four digits " +
		"and a phone number's last four digits. Every password, security code and " +
		"secret stays hidden. Each line is stored text, read back as it was stored: " +
		"a card can have expired since, and a password can have been changed on its " +
		"site. A payment goes ahead on the owner's yes to the spend.",
	Args:   VaultListArgs{},
	Result: VaultListResult{},
	Seats:  Agent | Worker,
}

var RequestFromOwner = Def{
	Name: RequestFromOwnerTool,
	Text: "Ask the owner for exactly one thing a page needs that vault_list lacks: " +
		"a login, a card or a card's security code, an address, a phone number, or a " +
		"secret such as a Known Traveler Number. Name in `fields` only the fields you " +
		"need from the owner. What you already have, you type into the page " +
		"yourself. For a login, put a username you already have in `username`, and " +
		"it goes on file with the password the owner sends. A login or a secret goes " +
		"on file for its `site`, the page you are on when `site` is null, and fills " +
		"anywhere under that site. To have a login or a secret on file fill on one " +
		"more host, such as gmail.com for a Google login, put that host in `also`. " +
		"The owner's link shows them that host, and it fills there once they say yes. " +
		"This link is the one way to ask the owner for any of these: they get it on " +
		"their phone and fill it in there. The work stops until they " +
		"answer, and then carries on where it left off, on this same page. The link " +
		"lasts thirty minutes and works once. A request nobody answers expires, and " +
		"nothing reminds them. Asking does not prove they will answer, so plan for " +
		"the answer never coming. What they send goes on file, and you type it into " +
		"the page with `vault_fill`. Where every field you name is already on file, " +
		"the owner is not asked and the answer names those fields for you to type. " +
		"The same link is how the owner reads their own secrets back. Where they ask " +
		"you what one of their passwords, card numbers or secrets is, set `show`. " +
		"They get a link to everything on file, under Cards, Passwords and whatever " +
		"else they keep there, with every secret masked and a button beside each one " +
		"that shows it. Name in `name` the one thing they asked about and the page " +
		"opens on it; leave `name` out and it opens on the whole vault. Say a value " +
		"in words at no point: you are not shown it either.",
	Args:   RequestArgs{},
	Result: RequestResult{},
	Tune:   []Tune{Choices("kind", vaultKinds()...), Desc("fields", vaultFields())},
	Seats:  Agent | Worker,
}

var VaultFill = Def{
	Name: VaultFillTool,
	Text: "Type one thing the owner has on file into one field on the page: a " +
		"login's username or password, a card number, an expiry, a security code, an " +
		"address line, a phone number, or a secret. Name the thing by the `kind` and " +
		"`name` vault_list gives it, and the one `field` of it to type. Name the " +
		"field on the page by its label, or give `at` where the tree shows the field " +
		"an address. The value is read and typed in the same moment. You are never " +
		"shown it, and the record keeps which field was typed. A login or a " +
		"secret types on a page under its own site and on each host the owner " +
		"approved, as vault_list shows them: a google.com login types on " +
		"accounts.google.com and on mail.google.com. On any other page nothing is " +
		"typed, and the answer names the page's site and the sites it fills on. A " +
		"card, an address and a phone number go into the field you name, on the page " +
		"you are on. Where the owner has nothing on file for that field, nothing is " +
		"typed and the answer says so: `request_from_owner` is how you get it. A " +
		"label that matches several fields is refused and nothing is typed. A ref " +
		"from a page you have left stops the call. A card's expiry is written the way " +
		"the field you name wants it: the field's own maximum length decides whether " +
		"it reads 0927, 09/27, 092027 or 09/2027. A dropdown of months, or of years, " +
		"is matched to the option that says the month or the year on file, and " +
		"nothing is typed into it. Where the page gives the month its own field and " +
		"the year its own field, name each field in its own call. The value is " +
		"written into the field and nothing more. It does not prove the page " +
		"accepted the value, and it does not prove any validation ran. An expiry is " +
		"the exception: it is read back out of the field after it goes in, and the " +
		"answer says whether the field holds the expiry on file.",
	Args:  VaultFillArgs{},
	Tune:  []Tune{Choices("kind", vaultKinds()...), Desc("field", vaultFieldNote()), Desc("at", AddressNote)},
	Seats: Worker,
	Flags: NeedsBrowser,
}

func VaultDefs() []model.ToolDef {
	return []model.ToolDef{VaultList.ToolDef(), RequestFromOwner.ToolDef(),
		VaultFill.With(Desc("at", AddressNote)).ToolDef()}
}

func vaultKinds() []string {
	kinds := make([]string, 0, len(vault.Shapes))
	for _, shape := range vault.Shapes {
		kinds = append(kinds, shape.Kind)
	}
	return kinds
}

func vaultFieldList() string {
	fields := make([]string, 0, len(vault.Shapes))
	for _, shape := range vault.Shapes {
		names := make([]string, 0, len(shape.Fields))
		for _, def := range shape.Fields {
			names = append(names, def.Name)
		}
		fields = append(fields, shape.Kind+": "+strings.Join(names, ", "))
	}
	return strings.Join(fields, "; ")
}

func vaultFields() string {
	return "The fields you need from the owner: the ones the page asks for that you do " +
		"not already have. " + vaultFieldList()
}

func vaultFieldNote() string {
	return "The one field of it to type. " + vaultFieldList()
}

func RequestCall(args json.RawMessage) RequestArgs {
	var in RequestArgs
	_ = json.Unmarshal(args, &in)
	fields := []string{}
	for _, field := range in.Fields {
		if trimmed := strings.TrimSpace(field); trimmed != "" {
			fields = append(fields, trimmed)
		}
	}
	return RequestArgs{
		Kind:     strings.TrimSpace(in.Kind),
		Name:     strings.TrimSpace(in.Name),
		Site:     strings.TrimSpace(in.Site),
		Username: strings.TrimSpace(in.Username),
		Also:     strings.TrimSpace(in.Also),
		Fields:   fields,
		Why:      strings.TrimSpace(in.Why),
		Show:     in.Show,
	}
}

func VaultFillCall(args json.RawMessage) VaultFillArgs {
	var in VaultFillArgs
	_ = json.Unmarshal(args, &in)
	return VaultFillArgs{
		Kind:  strings.TrimSpace(strings.ToLower(in.Kind)),
		Name:  strings.TrimSpace(in.Name),
		Field: strings.TrimSpace(strings.ToLower(in.Field)),
		Label: strings.TrimSpace(in.Label),
		At:    strings.TrimSpace(in.At),
	}
}

type VaultListResult struct {
	Status string `json:"status" enum:"ok|refused" desc:"ok: what is on file is in held. refused: this server has no vault."`
	Reason string `json:"reason,omitempty" enum:"not_on_this_server" desc:"The cause of the refusal."`
	Held   string `json:"held,omitempty" desc:"The items on file, one line each: the kind, the name, and for a login or a secret the sites it fills on. Every secret value is hidden."`
	Page   string `json:"page,omitempty" desc:"The owner's own vault page. It is theirs to keep and it does not expire. Send it where they want to read or check what is on file for themselves. Every secret on it is hidden until they press the button beside it. It opens for a phone that is signed in, and make_login_code signs one in."`
}

type RequestResult struct {
	Status  string   `json:"status" enum:"asked|held|refused" desc:"asked: the owner received a link. This step stops here and continues on this page when they answer. held: every requested field is already on file; the owner was not asked. refused: this server has no vault, or the call named no field the owner can fill."`
	Reason  string   `json:"reason,omitempty" enum:"not_on_this_server|bad_arguments" desc:"The cause of the refusal."`
	Request string   `json:"request,omitempty" desc:"The id of the request."`
	Fields  []string `json:"fields,omitempty" desc:"The fields the owner was asked for. When the step continues, the answer says which fields arrived, and vault_fill types them."`
	OnFile  []string `json:"on_file,omitempty" desc:"The fields already on file. The owner was not asked for them, and vault_fill types them."`
	Minutes int      `json:"minutes,omitempty" desc:"The number of minutes the owner's link lasts."`
	Detail  string   `json:"detail,omitempty" desc:"The exact error text."`
}
