package schema

import (
	"encoding/json"
	"strings"

	"errata-agent/internal/model"
)

const TellTool = "tell"

const (
	Yes = "yes"
	No  = "no"
)

type Unexpressed struct {
	Unspoken string `json:"unexpressed" null:"" desc:"Optional. If what you meant to do or say does not fit this shape — a kind that is missing, a field you needed, a distinction it cannot carry — say so here in a sentence. Leave it null when the shape was enough."`
}

type TellArgs struct {
	Messages []TellMessage `json:"messages" desc:"What the owner gets, in order: each entry is one message on their phone."`
	Channels []string      `json:"channels" null:"" enum:"imessage|whatsapp" desc:"The channels to send these messages on. Name more than one to send each message on each of them. Null sends them on the channel the owner last wrote on, or on another channel when that one is off."`
}

type TellMessage struct {
	Text   string `json:"text" desc:"What the owner reads in this message, whole. It is sent as written."`
	Attach string `json:"attach" null:"" desc:"The id of one artifact of this task to send on this message — artifact-01M2TEZ4B82F9H5M7K3N6P0R8S. A file from write or a PDF from print is one. A screenshot of a page a worker was on is one, and reading the worker's step lists its latest screenshots. A picture goes as a picture, anything else as a document. Null is the ordinary case."`
}

// tellList, tellAnswer and tellAttach are shared with other tool tables.
const (
	tellList = "`messages` is a list: each entry " +
		"is one message on their phone, in the order given. One call carries " +
		"everything you have for them at that moment — split it into messages as they " +
		"should land, rather than one call per message. A link they are to tap is a " +
		"message holding only the link. "
	tellAnswer = "A message that wants something back says so in its " +
		"own words. The answer says which messages " +
		"were sent. Sent does not prove that the message reached their phone. When " +
		"the channel refuses a message, the answer marks that message send_failed. " +
		"Silence from the owner does not prove that they read anything. "
	tellAttach = "An artifact you attach rides " +
		"on the message: a picture as a picture, anything else as a document. Where " +
		"an attachment cannot go, that message's words go without it and the answer " +
		"says so. A message that is sent cannot be taken back."
)

var Tell = Def{
	Name: TellTool,
	Text: "Write to the owner and keep working. " + tellList + "Send the moment you hold something they can " +
		"use. Do not send status updates. Say what you are doing when you start, and " +
		"when something changes. " + tellAnswer + "Their reply reaches you on a later " +
		"turn, or never, and nothing waits on this call. " + tellAttach,
	Args:   TellArgs{},
	Result: TellResult{},

	Seats: Agent,
	Flags: OwnWriting,
}

func TellDef() model.ToolDef { return Tell.ToolDef() }

func TellCall(args json.RawMessage) TellArgs {
	var in TellArgs
	_ = json.Unmarshal(args, &in)
	out := TellArgs{}
	for _, one := range in.Channels {
		if one = strings.ToLower(strings.TrimSpace(one)); one != "" {
			out.Channels = append(out.Channels, one)
		}
	}
	for _, one := range in.Messages {
		out.Messages = append(out.Messages, TellMessage{
			Text:   strings.TrimSpace(one.Text),
			Attach: strings.TrimSpace(one.Attach),
		})
	}
	return out
}

type TellSent struct {
	N        int    `json:"n" desc:"The position of this message in the call, counted from 1."`
	Artifact string `json:"artifact,omitempty" desc:"The artifact id of this message on the record."`
	Chars    int    `json:"chars,omitempty" desc:"The number of characters sent."`
	Attach   string `json:"attach,omitempty" desc:"The artifact id this message was told to attach."`
	Attached string `json:"attached,omitempty" enum:"picture|file" desc:"picture: the tool sent the artifact on the message as a picture. file: the tool sent the artifact on the message as a document."`
	Dropped  string `json:"dropped,omitempty" desc:"The artifact id the tool could not attach. The text went without it."`
	Shown    string `json:"shown,omitempty" enum:"yes|no" desc:"Set when this message was told to attach a picture. yes: the picture was shown to you before this call. no: it was not shown to you."`
	Reason   string `json:"reason,omitempty" enum:"no_words|not_on_record|vault_typed|nothing_to_send|no_address|share_failed|send_failed|store_error" desc:"no_words: this entry had no text, so the tool sent nothing for it. not_on_record: no artifact has that id. vault_typed: the picture shows a page that received a vault secret, so it must not leave. nothing_to_send: that artifact holds no file and no words, so there was nothing to put on the message. no_address: the tool could not give the channel an address to fetch the artifact from. share_failed: the tool could not make the artifact fetchable. send_failed: the channel did not accept the message. store_error: the record did not accept the write, so the tool sent nothing."`
	Detail   string `json:"detail,omitempty" desc:"The exact error text."`

	Channels []TellChannel `json:"channels,omitempty" desc:"One entry per channel the message was for."`
}

type TellChannel struct {
	Channel string `json:"channel" desc:"The channel's name."`
	Status  string `json:"status" enum:"sent|refused|off|unknown" desc:"sent: the channel accepted the message. refused: the channel did not accept it. off: the channel is not set up here, so the tool did not try it. unknown: no channel here has that name."`
	Code    int    `json:"code,omitempty" desc:"The error code the channel's provider answered with."`
	Detail  string `json:"detail,omitempty" desc:"The reason the channel's provider gave."`
}

type TellResult struct {
	Status string     `json:"status" enum:"ok|partial|refused" desc:"ok: the tool sent every message. partial: the tool sent some messages, or sent one without its attachment. refused: the tool sent nothing."`
	Reason string     `json:"reason,omitempty" enum:"nothing_given" desc:"nothing_given: no entry of the call had text."`
	Sent   []TellSent `json:"sent,omitempty" desc:"One entry per message of the call. A message with no problem carries n, artifact, chars, channels and what it attached."`
}
