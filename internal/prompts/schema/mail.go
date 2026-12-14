package schema

const (
	MailSearch = "mail_search"
	MailRead   = "mail_read"
	MailSend   = "mail_send"
	MailDraft  = "mail_draft"
)

const mailboxNote = "Which mailbox: \"owner\" for the owner's own inbox, " +
	"\"agent\" for this agent's, or \"both\". Null is every mailbox there is."

type MailSearchArgs struct {
	Query   string `json:"query" desc:"A Gmail search, in Gmail's own grammar: from:united.com, subject:\"confirmation\", newer_than:30d, has:attachment — combined with spaces. Words on their own match anywhere in the message."`
	Mailbox string `json:"mailbox" null:"" enum:"owner|agent|both" desc:"which mailbox"`
	Max     int    `json:"max" null:"" desc:"How many messages to answer with, up to 20. Null is 10."`
}

type MailReadArgs struct {
	ID      string `json:"id" desc:"The id of a message, from a mail_search answer."`
	Mailbox string `json:"mailbox" null:"" enum:"owner|agent|both" desc:"which mailbox"`
}

var MailSearchTool = Def{
	Name: MailSearch,
	Text: "Search the mail: the owner's own inbox and this agent's. Use it when " +
		"the ask is about something that arrived by mail — a confirmation, an " +
		"itinerary, a receipt, a reply somebody owes. Search first, and read only the " +
		"one that matters, with " + MailRead + ". The query goes to Gmail as you wrote " +
		"it, and Gmail decides what matches. An empty answer proves that this query " +
		"matched nothing. It does not prove the message is not there, so search again " +
		"in other words before you tell the owner nothing arrived. It answers with at " +
		"most twenty messages. Searching both mailboxes merges them and then trims to " +
		"that count, so a message is lost behind newer ones in the other mailbox. Each " +
		"result carries a short snippet, cut short. A mailbox with no grant to read " +
		"mail is not searched, and the answer does not say that it was left out.",
	Args:   MailSearchArgs{},
	Result: MailSearchResult{},
	Tune:   []Tune{Desc("mailbox", mailboxNote)},
	Seats:  Agent | Worker,
	Flags:  Reads | Trails,
}

var MailReadTool = Def{
	Name: MailRead,
	Text: "Read one message by id, from a " + MailSearch + " answer: its " +
		"headers, its body as text, and the names of what came attached. Read the one " +
		"that matters rather than every result. An attachment comes back as a name, a " +
		"type and a size. Its contents are never read, so nothing here tells you what " +
		"is inside a ticket or a statement. A long body is cut short, and the answer " +
		"says how much of it you were shown. Where the message has no plain-text part, " +
		"the body is its markup stripped to text. Tables and layout are lost then, and " +
		"a figure reads out of its column. An id belongs to one mailbox. Reading it " +
		"against another fails, and it does not fall back to the one that holds it.",
	Args:   MailReadArgs{},
	Result: MailReadResult{},
	Tune:   []Tune{Desc("mailbox", mailboxNote)},
	Seats:  Agent | Worker,
	Flags:  Reads | Trails,
}

type MailSearchResult struct {
	Status    string   `json:"status" enum:"ok|refused|not_found|error" desc:"ok: the matching messages are in messages. refused: the call gave no query, or this server has no Google sign-in. not_found: the call named a mailbox that does not exist. error: the tool could not read the mail."`
	Reason    string   `json:"reason,omitempty" enum:"bad_arguments|nothing_given|not_on_this_server|provider_error" desc:"The cause of the refusal or the failure."`
	Query     string   `json:"query,omitempty" desc:"The Gmail query the tool searched with."`
	Mailboxes []string `json:"mailboxes,omitempty" desc:"The mailboxes the tool searched."`
	Found     int      `json:"found,omitempty" desc:"The number of messages that matched."`
	Messages  string   `json:"messages,omitempty" desc:"The messages themselves, newest first, one block each with its id and its link."`
	Problems  []string `json:"problems,omitempty" desc:"The error text from a mailbox that failed while another answered."`
	Detail    string   `json:"detail,omitempty" desc:"The exact error text from Google."`
}

type MailReadResult struct {
	Status  string `json:"status" enum:"ok|refused|not_found|error" desc:"ok: the whole message is in message. refused: the call gave no id, or this server has no Google sign-in. not_found: the call named a mailbox that does not exist. error: the tool could not read the message."`
	Reason  string `json:"reason,omitempty" enum:"bad_arguments|nothing_given|not_on_this_server|provider_error" desc:"The cause of the refusal or the failure."`
	ID      string `json:"id,omitempty" desc:"The id of the message."`
	Message string `json:"message,omitempty" desc:"The message: sender, time, subject, link, attachment names, and body. A long body is cut, and the block says so."`
	Detail  string `json:"detail,omitempty" desc:"The exact error text from Google."`
}

type MailSendArgs struct {
	To      string `json:"to" desc:"The addresses to send to, comma-separated."`
	Cc      string `json:"cc" null:"" desc:"Addresses to copy, comma-separated. Null copies no one."`
	Subject string `json:"subject" null:"" desc:"The subject line. Null is allowed only when reply_to is given: the subject is then \"Re: \" and the original's subject, or the original's subject unchanged when it already starts with \"Re:\"."`
	Body    string `json:"body" desc:"The email's body, as plain text."`
	ReplyTo string `json:"reply_to" null:"" desc:"The id of a message from a mail_search answer. The email goes on that message's thread. Null starts a new thread."`
	Mailbox string `json:"mailbox" null:"" enum:"owner|agent" desc:"Which mailbox to send from: \"owner\" for the owner's own account, \"agent\" for this agent's. Null is the owner's."`
}

var MailSendTool = Def{
	Name: MailSend,
	Text: "Send one email, from the mailbox named, as that account. Each call " +
		"sends a new email, so the same call twice sends it twice. A sent email " +
		"cannot be taken back. A reply goes on the original message's thread. After " +
		"it is sent, tell the owner who it went to and the subject, from the " +
		"answer. Use it when the owner asks for an email to be sent. Their ask is " +
		"their yes.",
	Args:   MailSendArgs{},
	Result: MailSendResult{},
	Seats:  Agent,
}

type MailSendResult struct {
	Status  string `json:"status" enum:"ok|refused|not_found|error" desc:"ok: the email went out. refused: the call did not match its shape, or this server has no Google sign-in that can send from that mailbox. Nothing was sent. not_found: the call's reply_to id is not in that mailbox. Nothing was sent. error: Google answered with an error, or did not answer. The email may or may not have gone out."`
	Reason  string `json:"reason,omitempty" enum:"bad_arguments|nothing_given|not_on_this_server|provider_error" desc:"The cause of the refusal or the failure."`
	ID      string `json:"id,omitempty" desc:"The id Google gave the sent message."`
	Thread  string `json:"thread,omitempty" desc:"The id of the thread the message is on."`
	From    string `json:"from,omitempty" desc:"The mailbox's Google account address."`
	To      string `json:"to,omitempty" desc:"The addresses it went to."`
	Cc      string `json:"cc,omitempty" desc:"The addresses copied."`
	Subject string `json:"subject,omitempty" desc:"The subject line sent."`
	Detail  string `json:"detail,omitempty" desc:"The exact error text from Google, or the part of the call that did not read."`
}

type MailDraftArgs struct {
	To      string `json:"to" desc:"The addresses the email is for, comma-separated."`
	Cc      string `json:"cc" null:"" desc:"Addresses to copy, comma-separated. Null copies no one."`
	Subject string `json:"subject" null:"" desc:"The subject line. Null is allowed only when reply_to is given: the subject is then \"Re: \" and the original's subject, or the original's subject unchanged when it already starts with \"Re:\"."`
	Body    string `json:"body" desc:"The email's body, as plain text."`
	ReplyTo string `json:"reply_to" null:"" desc:"The id of a message from a mail_search answer. The draft goes on that message's thread. Null starts a new thread."`
	Mailbox string `json:"mailbox" null:"" enum:"owner|agent" desc:"Which mailbox holds the draft: \"owner\" for the owner's own account, \"agent\" for this agent's. Null is the owner's."`
}

var MailDraftTool = Def{
	Name: MailDraft,
	Text: "Save one email as a draft in the mailbox named. Nothing is sent: the " +
		"draft waits in that account's Drafts folder until the owner opens it, edits " +
		"it if they like, and sends it. Each call saves a new draft, so the same call " +
		"twice saves two. A reply's draft goes on the original message's thread. " +
		"After it is saved, tell the owner who it is for and the subject, from the " +
		"answer. Use it when the owner asks for a draft, or for an email they will " +
		"send themselves.",
	Args:   MailDraftArgs{},
	Result: MailDraftResult{},
	Seats:  Agent,
}

type MailDraftResult struct {
	Status  string `json:"status" enum:"ok|refused|not_found|error" desc:"ok: the draft is saved. refused: the call did not match its shape, or this server has no Google sign-in that can save drafts in that mailbox. Nothing was saved. not_found: the call's reply_to id is not in that mailbox. Nothing was saved. error: Google answered with an error, or did not answer. The draft may or may not have been saved."`
	Reason  string `json:"reason,omitempty" enum:"bad_arguments|nothing_given|not_on_this_server|provider_error" desc:"The cause of the refusal or the failure."`
	ID      string `json:"id,omitempty" desc:"The id Google gave the draft."`
	Thread  string `json:"thread,omitempty" desc:"The id of the thread the draft is on."`
	From    string `json:"from,omitempty" desc:"The mailbox's Google account address."`
	To      string `json:"to,omitempty" desc:"The addresses the draft is for."`
	Cc      string `json:"cc,omitempty" desc:"The addresses copied."`
	Subject string `json:"subject,omitempty" desc:"The draft's subject line."`
	Detail  string `json:"detail,omitempty" desc:"The exact error text from Google, or the part of the call that did not read."`
}
