package parse

import (
	"encoding/json"
	"strings"

	"errata-agent/internal/prompts/schema"
)

const (
	MemoMalformed = "memo_malformed"

	RuleMemoUnreadable = "memo_unreadable"
	RuleMemoNoCall     = "memo_no_call"
	RuleMemoEmpty      = "memo_empty"
	RuleMemoTooLong    = "memo_too_long"
)

type Composed struct {
	Memo string
}

type MemoContext struct {
	Tokens int
}

func ParseCompose(args json.RawMessage, ctx MemoContext) (*Composed, *Fault) {
	var in schema.ComposeArgs
	if err := json.Unmarshal(args, &in); err != nil {
		return nil, fault(MemoMalformed, RuleMemoUnreadable,
			"the arguments of compose are not the object its schema asks for: %s", err)
	}
	memo := strings.TrimSpace(in.Memo)
	if memo == "" {
		return nil, fault(MemoMalformed, RuleMemoEmpty,
			"this pass wrote no memo, which would leave the next turn nothing at all "+
				"of the exchanges that fell out")
	}
	if ctx.Tokens > 0 && estTokens(len(memo)) > ctx.Tokens {
		return nil, fault(MemoMalformed, RuleMemoTooLong,
			"the memo is about %d tokens and at most %d may stand at the head of the "+
				"window: it is a handoff to the next turn, not the stretch written out "+
				"again", estTokens(len(memo)), ctx.Tokens)
	}
	return &Composed{Memo: memo}, nil
}

func estTokens(chars int) int { return (chars + 3) / 4 }
