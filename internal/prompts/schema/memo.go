package schema

import "errata-agent/internal/model"

const ComposeTool = "compose"

type ComposeArgs struct {
	Memo string `json:"memo" desc:"The memo, whole: what the next turn of this conversation has to know now that the oldest exchanges are gone. It replaces what stood there, so everything that still matters is in it — written again, never appended to. Where the wording matters, quote the owner word for word; copy every id and every URL exactly."`
	Unexpressed
}

var Compose = Def{
	Name: ComposeTool,
	Text: "Write the memo that stands where the oldest exchanges were. This is " +
		"the whole of your reply: make this call once and nothing else. What you " +
		"write replaces the memo, so it carries everything still live in the " +
		"conversation itself — what the owner said that still governs, the facts " +
		"stated in that stretch that still matter, and what nobody has answered " +
		"yet. The work in flight has its own render and is not this memo's " +
		"subject. The exchanges " +
		"themselves are gone from the conversation once you have written; only " +
		"this stands for them.",
	Args:  ComposeArgs{},
	Seats: Writer,
	Flags: OwnWriting,
}

func ComposeDef() model.ToolDef { return Compose.ToolDef() }
