package trial

import (
	"context"
	"fmt"
	"strings"
)

// OwnerSilent is what the owner model writes when a message needs no reply.
const OwnerSilent = "NOTHING"

const ownerSystem = `You own a phone. An assistant works for you and sends you text messages. You read its new messages and decide whether to reply.

What you want and what you know:
%s

Reply only when a message asks you something, or needs your yes or no before the assistant can go on. A message that says what the assistant is doing, or reports what it did, gets no reply.

A reply is one or two short sentences, written the way a person texts. Answer from what you want and know, above. When a question asks for something you do not know, say that you do not know. Do not ask the assistant questions. Do not tell it how to do its work.

When you do not reply, write exactly: ` + OwnerSilent

// OwnerTurn is one reading of the agent's new messages by the owner model.
// Said is empty when the owner did not reply.
type OwnerTurn struct {
	Read  []string `json:"read"`
	Said  string   `json:"said,omitempty"`
	Model string   `json:"model,omitempty"`
	Ms    int64    `json:"ms,omitempty"`
	Error string   `json:"error,omitempty"`
}

type talkLine struct {
	owner bool
	text  string
}

type ownerTalk struct {
	lines []talkLine
	turns []OwnerTurn
}

func newOwnerTalk(goal string) *ownerTalk {
	return &ownerTalk{lines: []talkLine{{owner: true, text: goal}}}
}

func (o *ownerTalk) heard(text string) { o.lines = append(o.lines, talkLine{text: text}) }

func (o *ownerTalk) said(text string) {
	o.lines = append(o.lines, talkLine{owner: true, text: text})
}

func (o *ownerTalk) user(fresh []string) string {
	var b strings.Builder
	b.WriteString("The conversation so far, oldest first:\n\n")
	for _, line := range o.lines {
		who := "Assistant"
		if line.owner {
			who = "You"
		}
		fmt.Fprintf(&b, "%s: %s\n\n", who, line.text)
	}
	b.WriteString("New from the assistant:\n\n")
	for _, text := range fresh {
		fmt.Fprintf(&b, "Assistant: %s\n\n", text)
	}
	b.WriteString("Your reply, or " + OwnerSilent + ":")
	return b.String()
}

// ownerReply returns the owner's reply to fresh, or "" when the owner does not
// reply. It returns false when the owner model could not be asked.
func (r *runner) ownerReply(ctx context.Context, t Trial, fresh []string) (string, bool) {
	var answer struct {
		Text  string `json:"text"`
		Model string `json:"model"`
		Ms    int64  `json:"ms"`
	}
	turn := OwnerTurn{Read: fresh}
	err := r.agent.post(ctx, "/trial/owner", map[string]string{
		"system": fmt.Sprintf(ownerSystem, strings.TrimSpace(t.Owner)),
		"user":   r.talk.user(fresh),
	}, &answer)
	if err != nil {
		turn.Error = err.Error()
		r.talk.turns = append(r.talk.turns, turn)
		r.fault("the owner could not be asked: %v", err)
		return "", false
	}
	turn.Model, turn.Ms = answer.Model, answer.Ms
	for _, text := range fresh {
		r.talk.heard(text)
	}
	reply := strings.TrimSpace(answer.Text)
	if strings.EqualFold(strings.Trim(reply, " .!\"'`"), OwnerSilent) {
		reply = ""
	}
	turn.Said = reply
	r.talk.turns = append(r.talk.turns, turn)
	if reply == "" {
		r.printf("  the owner read %s and did not reply\n", messages(len(fresh)))
	}
	return reply, true
}

func messages(n int) string {
	if n == 1 {
		return "1 message"
	}
	return fmt.Sprintf("%d messages", n)
}
