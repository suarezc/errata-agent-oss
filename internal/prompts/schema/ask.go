package schema

import (
	"encoding/json"
	"strings"
)

const (
	AskTool   = "ask"
	SteerTool = "steer"
)

type AskArgs struct {
	Question string `json:"question" desc:"What you need to know, in full, as if to someone who cannot see your page. Say why it matters to the work, and where there are options, name them."`
}

type SteerArgs struct {
	Worker string `json:"worker" desc:"The worker this is for."`
	Text   string `json:"text" desc:"What to tell it, in the owner's own words where they answered a question. Do not turn a partial instruction into a plan."`
}

var Ask = Def{
	Name: AskTool,
	Text: "Stop and ask for something only the owner can give. Ask which of two " +
		"things they want, a code that was sent to them, or a detail no page holds. Ask " +
		"only for what changes what you do next, and ask once. Put everything you need " +
		"in the one question. The call does not come back until the answer does, and " +
		"your browser and your page are held while you wait. " +
		"What comes back is what the conversation with the owner relayed to you. It is " +
		"not guaranteed to be their exact words, so read it as their instruction and " +
		"not as a quotation. A login, a card, an address, a phone number or a secret " +
		"of the owner's is asked for with `request_from_owner`.",
	Args:   AskArgs{},
	Result: AskResult{},
	Seats:  Worker,
	Flags:  OwnWriting,
}

var Steer = Def{
	Name: SteerTool,
	Text: "Send something to a worker of yours that is running or parked: the " +
		"answer to what it asked, or a correction the owner has just made. Use the " +
		"owner's own words where they are the answer. A worker that is waiting on an " +
		"answer carries on the moment this arrives. A worker that is in the middle of " +
		"a turn reads this on its next turn, and not now. A parked worker starts again " +
		"on the page it holds and reads this first. It answers that there is no such " +
		"worker where the one you named has finished, failed, been dismissed or been " +
		"retired. That answer does " +
		"not prove the worker never ran, and it does not undo what it already did. " +
		"What you send is information for the worker. Where it carries the owner's " +
		"own yes to a thing that spends their money or leaves their space, say so in " +
		"their words, and the worker acts on it.",
	Args:   SteerArgs{},
	Result: SteerResult{},
	Seats:  Agent,
	Flags:  OwnWriting,
}

func AskCall(args json.RawMessage) string {
	var in AskArgs
	_ = json.Unmarshal(args, &in)
	return strings.TrimSpace(in.Question)
}

func SteerCall(args json.RawMessage) SteerArgs {
	var in SteerArgs
	_ = json.Unmarshal(args, &in)
	return SteerArgs{Worker: strings.TrimSpace(in.Worker), Text: strings.TrimSpace(in.Text)}
}

type AskResult struct {
	Status string `json:"status" enum:"answered|no_answer|timed_out|refused" desc:"answered: the owner's answer is in words. no_answer: the owner was asked and gave no answer. timed_out: this run stopped waiting; the planned act did not happen. refused: the call gave no question, or this server has no channel to the owner."`
	Reason string `json:"reason,omitempty" enum:"nothing_given|not_on_this_server" desc:"The cause of the refusal."`
	Words  string `json:"words,omitempty" desc:"The answer the conversation relayed. It is the owner's instruction, not always their exact words."`
}

type SteerResult struct {
	Status string `json:"status" enum:"carried_on|next_turn|not_found|refused" desc:"carried_on: the worker was waiting on a question and now continues. next_turn: the worker is busy, or was parked and starts again, and reads this on its next turn. not_found: that worker finished, failed, was dismissed or was retired; its completed work stands. refused: the call gave no worker or no text, or this server runs no workers."`
	Reason string `json:"reason,omitempty" enum:"nothing_given|not_on_this_server" desc:"The cause of the refusal."`
	Worker string `json:"worker,omitempty" desc:"The id of the worker."`
}
