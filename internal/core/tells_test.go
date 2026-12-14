package core

import (
	"encoding/json"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
)

func tellCall(messages ...string) *model.MockCall {
	type message struct {
		Text   string  `json:"text"`
		Attach *string `json:"attach"`
	}
	args := struct {
		Messages []message `json:"messages"`
	}{}
	for _, one := range messages {
		args.Messages = append(args.Messages, message{Text: one})
	}
	encoded, err := json.Marshal(args)
	if err != nil {
		panic(err)
	}
	return model.Calls(schema.TellTool, string(encoded))
}

func telling(when string, messages ...string) []model.MockRule {
	return []model.MockRule{
		{When: when, Times: 1, Call: tellCall(messages...)},
		{When: when, Times: 1, Reply: ""},
	}
}

func tellingEach(times int, when string, messages ...string) []model.MockRule {
	out := []model.MockRule{}
	for i := 0; i < times; i++ {
		out = append(out, telling(when, messages...)...)
	}
	return out
}

func telling2(when string, messages ...string) []model.MockRule {
	return []model.MockRule{
		{When: when, Unless: writerMarker, Times: 1, Call: tellCall(messages...)},
		{When: when, Unless: writerMarker, Times: 1, Reply: ""},
	}
}

func loopIdle(c *Core) bool {
	w := c.win(c.loopChannel())
	if !w.running.TryLock() {
		return false
	}
	w.running.Unlock()
	return true
}

func tellsAndEnds(when, said, note string) []model.MockRule {
	return []model.MockRule{
		{When: when, Times: 1, Call: tellCall(said)},
		{When: when, Times: 1, Reply: note},
	}
}
