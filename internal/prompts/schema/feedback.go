package schema

import (
	"encoding/json"
	"strings"
)

const FeedbackTool = "feedback"

type FeedbackArgs struct {
	Text string `json:"text" desc:"What happened and what should change, for a reader who was not in this conversation: the tool or site, what you asked of it, and what it answered. Where the report is the owner's complaint, their words go in it as they wrote them."`
}

var Feedback = Def{
	Name: FeedbackTool,
	Text: "This tool sends a message to the developers of this agent. Do not send without " +
		"user approval. You may suggest the user send feedback when it is relevant or helpful",
	Args:   FeedbackArgs{},
	Result: FeedbackResult{},
	Seats:  Agent,
	Flags:  OwnWriting,
}

type FeedbackResult struct {
	Status string `json:"status" enum:"ok|refused|error" desc:"ok: the report is filed. refused: nothing was filed. error: the record did not accept the report."`
	Reason string `json:"reason,omitempty" enum:"bad_arguments" desc:"bad_arguments: text is empty."`
	Report string `json:"report,omitempty" desc:"The filed report's id."`
	Detail string `json:"detail,omitempty" desc:"The exact error text."`
}

func FeedbackCall(args json.RawMessage) FeedbackArgs {
	var in FeedbackArgs
	_ = json.Unmarshal(args, &in)
	in.Text = strings.TrimSpace(in.Text)
	return in
}
