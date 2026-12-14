package schema

const RevokeSession = "revoke_session"

type RevokeSessionArgs struct{}

var RevokeSessionTool = Def{
	Name: RevokeSession,
	Text: "End every session on the owner's own page here. Use it when the owner " +
		"asks to revoke their session. Use it when they say a phone or a cookie of " +
		"theirs is in the wrong hands. It ends every session on every browser and " +
		"every device, the owner's own included. It cannot end one session and leave " +
		"the rest. It cannot be undone, and the owner signs in again later.",
	Args:   RevokeSessionArgs{},
	Result: RevokeResult{},
	Seats:  Agent | Worker,
	Flags:  OwnWriting,
}

type RevokeResult struct {
	Status string `json:"status" enum:"ok|refused|error" desc:"ok: the tool signed every browser out of the owner's page. refused: the tool revoked nothing. error: the tool could not end the sessions."`
	Reason string `json:"reason,omitempty" enum:"not_on_this_server|store_error" desc:"not_on_this_server: this server has no session storage."`
	Detail string `json:"detail,omitempty" desc:"The exact error text."`
}

const LoginCode = "make_login_code"

type LoginCodeArgs struct{}

var LoginCodeTool = Def{
	Name: LoginCode,
	Text: "Make a code that signs the owner in to their own pages: the page that " +
		"says what you owe them and what you are running, and the vault page that " +
		"says what you hold for them. Use it when they ask to get in, and use it " +
		"when you send them either address. The answer is the code and the address. " +
		"Say both to the owner in your own words: nothing else sends the code to " +
		"them. They type the code at that address, and the phone they type it on " +
		"stays signed in for thirty days. One code signs one browser in, once, and " +
		"lasts five minutes. Make another whenever they ask again.",
	Args:   LoginCodeArgs{},
	Result: LoginCodeResult{},
	Seats:  Agent,
	Flags:  OwnWriting,
}

type LoginCodeResult struct {
	Status  string `json:"status" enum:"ok|refused|error" desc:"ok: the code is in code. refused: this server has no owner page. error: the code could not be made."`
	Reason  string `json:"reason,omitempty" enum:"not_on_this_server|store_error" desc:"not_on_this_server: this server keeps no owner page."`
	Code    string `json:"code,omitempty" desc:"The code the owner types. Eight digits."`
	Page    string `json:"page,omitempty" desc:"The address the owner types it at."`
	Minutes int    `json:"minutes,omitempty" desc:"The number of minutes the code lasts."`
	Detail  string `json:"detail,omitempty" desc:"The exact error text."`
}
