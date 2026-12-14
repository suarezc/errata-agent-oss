package schema

import (
	"encoding/json"
	"strings"
)

const ReactTool = "react"

const (
	TapbackEmoji = "emoji"

	ReactAdd = "add"

	ReactRemove = "remove"
)

const (
	ReasonNoTapbacks = "no_tapbacks"

	ReasonNothingToReactTo = "nothing_to_react_to"

	ReasonSendFailed = "send_failed"
)

type ReactArgs struct {
	Tapback   string `json:"tapback" enum:"love|like|dislike|laugh|emphasize|question|emoji" desc:"Which tapback. love is a heart, like a thumb up, dislike a thumb down, laugh a ha ha, emphasize two exclamation marks, question a question mark. emoji is any other emoji, which goes in the emoji field."`
	Emoji     string `json:"emoji" null:"" desc:"The one emoji to put on the message, where tapback is emoji: 🎉. Null for every other tapback."`
	Operation string `json:"operation" enum:"add|remove" desc:"add: put this tapback on the message. remove: take this tapback off the message, naming the same tapback you put on it."`
	Unexpressed
}

var React = Def{
	Name: ReactTool,
	Text: "Put a tapback on the last message the owner sent you. They see it on " +
		"that message on their phone, in the corner of the bubble. `tapback` says " +
		"which one, and `emoji` carries any emoji the six named ones do not cover.\n\n" +
		"A tapback is an acknowledgement and not an answer. Use it where a heart or a " +
		"thumb is the whole of what you have to say: the owner told you something and " +
		"nothing is asked of you, or they asked for something and you are starting on " +
		"it. Where they asked a question, answer it with `tell`. A tapback and a " +
		"message can both go on the same turn.\n\n" +
		"`operation` is add to put one on and remove to take one off. Removing needs " +
		"the same `tapback` you added. One tapback of each kind stands on a message, " +
		"so adding the same one twice leaves one.\n\n" +
		"The answer quotes the message it landed on. Tapbacks go over iMessage and " +
		"RCS. Where the chat takes none — a group chat, or SMS — the answer says so " +
		"and nothing is sent.",
	Args:   ReactArgs{},
	Result: ReactResult{},
	Seats:  Agent,
	Flags:  OwnWriting,
}

type ReactResult struct {
	Status    string `json:"status" enum:"ok|refused|error" desc:"ok: the tapback is on the owner's message. refused: the tool sent nothing. error: the channel did not accept it."`
	Reason    string `json:"reason,omitempty" enum:"bad_arguments|no_tapbacks|nothing_to_react_to|send_failed" desc:"bad_arguments: the call named no tapback, or named emoji and gave none. no_tapbacks: that chat takes no tapbacks — the owner's channel carries none, or the message is in a group chat, or it came over SMS. nothing_to_react_to: the owner has sent nothing on a channel that carries tapbacks, so there is no message to land on. send_failed: the channel refused the tapback."`
	Tapback   string `json:"tapback,omitempty" desc:"The tapback that went on the message, as it was named."`
	Operation string `json:"operation,omitempty" enum:"add|remove" desc:"What the tool did with it."`
	On        string `json:"on,omitempty" desc:"The message it landed on, quoted and clipped."`
	Detail    string `json:"detail,omitempty" desc:"The exact error text."`
}

func ReactCall(args json.RawMessage) ReactArgs {
	var in ReactArgs
	_ = json.Unmarshal(args, &in)
	in.Tapback = strings.ToLower(strings.TrimSpace(in.Tapback))
	in.Emoji = strings.TrimSpace(in.Emoji)
	in.Operation = strings.ToLower(strings.TrimSpace(in.Operation))
	if in.Operation == "" {
		in.Operation = ReactAdd
	}
	return in
}

func Tapbacks() []string {
	return []string{"love", "like", "dislike", "laugh", "emphasize", "question"}
}

func TapbackNamed(name string) bool {
	for _, one := range Tapbacks() {
		if one == name {
			return true
		}
	}
	return false
}
