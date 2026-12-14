package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"errata-agent/internal/google"
	"errata-agent/internal/prompts/schema"
)

const MailSnippetChars = 300

const ErrNoMail = "this agent has no Google sign-in that can read mail"

func MailSearchCall(ctx context.Context, boxes google.Mailboxes, timezone string,
	args json.RawMessage) string {

	var in schema.MailSearchArgs
	if len(args) > 0 {
		if err := json.Unmarshal(args, &in); err != nil {
			return schema.Answer(schema.MailSearchResult{Status: schema.StatusRefused,
				Reason: schema.ReasonBadArguments, Detail: err.Error()})
		}
	}
	return SearchMail(ctx, boxes, timezone, in)
}

func MailReadCall(ctx context.Context, boxes google.Mailboxes, timezone string,
	args json.RawMessage) string {

	var in schema.MailReadArgs
	if len(args) > 0 {
		if err := json.Unmarshal(args, &in); err != nil {
			return schema.Answer(schema.MailReadResult{Status: schema.StatusRefused,
				Reason: schema.ReasonBadArguments, Detail: err.Error()})
		}
	}
	return ReadMail(ctx, boxes, timezone, in)
}

func SearchMail(ctx context.Context, boxes google.Mailboxes, timezone string,
	in schema.MailSearchArgs) string {

	query := strings.TrimSpace(in.Query)
	switch {
	case len(boxes) == 0:
		return schema.Answer(schema.MailSearchResult{Status: schema.StatusRefused,
			Reason: schema.ReasonNotOnThisServer, Detail: ErrNoMail})
	case query == "":
		return schema.Answer(schema.MailSearchResult{Status: schema.StatusRefused,
			Reason: schema.ReasonNothingGiven})
	}
	which, err := mailboxesNamed(boxes, in.Mailbox)
	if err != nil {
		return schema.Answer(schema.MailSearchResult{Status: schema.StatusNotFound,
			Query: query, Detail: err.Error()})
	}
	max, asked := google.Served(in.Max)
	found, total, problems := boxes.SearchAll(ctx, which, query, max)
	out := schema.MailSearchResult{Status: schema.StatusOK, Query: query,
		Mailboxes: mailboxNames(which), Found: total}
	if len(problems) == len(which) {
		out.Status, out.Reason = schema.StatusError, schema.ReasonProviderError
		out.Detail, out.Found = problems[0].Error(), 0
		return schema.Answer(out)
	}
	if len(found) > 0 {
		out.Messages = MailSearchText(found, zoneOf(timezone))
	}
	if note := mailCutNote(asked, total, len(found)); note != "" {
		out.Messages = strings.TrimLeft(out.Messages+"\n"+note, "\n")
	}
	out.Problems = said(problems)
	return schema.Answer(out)
}

func mailCutNote(asked string, found, shown int) string {
	notes := []string{}
	if found > shown {
		notes = append(notes, fmt.Sprintf(
			"[merged: %d of %d messages shown, newest first across the mailboxes searched]",
			shown, found))
	}
	if asked != "" {
		notes = append(notes, asked)
	}
	return strings.Join(notes, "\n")
}

func mailboxNames(which []google.Identity) []string {
	names := make([]string, 0, len(which))
	for _, identity := range which {
		names = append(names, string(identity))
	}
	return names
}

func said(problems []error) []string {
	if len(problems) == 0 {
		return nil
	}
	out := make([]string, 0, len(problems))
	for _, problem := range problems {
		out = append(out, problem.Error())
	}
	return out
}

func ReadMail(ctx context.Context, boxes google.Mailboxes, timezone string,
	in schema.MailReadArgs) string {

	id := strings.TrimSpace(in.ID)
	switch {
	case len(boxes) == 0:
		return schema.Answer(schema.MailReadResult{Status: schema.StatusRefused,
			Reason: schema.ReasonNotOnThisServer, Detail: ErrNoMail})
	case id == "":
		return schema.Answer(schema.MailReadResult{Status: schema.StatusRefused,
			Reason: schema.ReasonNothingGiven})
	}

	which, err := mailboxesNamed(boxes, in.Mailbox)
	if err != nil {
		return schema.Answer(schema.MailReadResult{Status: schema.StatusNotFound,
			ID: id, Detail: err.Error()})
	}
	problems := []error{}
	for _, identity := range which {
		full, err := boxes[identity].Read(ctx, id)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		return schema.Answer(schema.MailReadResult{Status: schema.StatusOK, ID: id,
			Message: MailReadText(full, zoneOf(timezone))})
	}
	return schema.Answer(schema.MailReadResult{Status: schema.StatusError, ID: id,
		Reason: schema.ReasonProviderError, Detail: problems[0].Error()})
}

func mailboxesNamed(boxes google.Mailboxes, named string) ([]google.Identity, error) {
	name := strings.ToLower(strings.TrimSpace(named))
	if name == "" || name == "both" || name == "all" {
		return boxes.Which(), nil
	}
	identity, err := google.ParseIdentity(name)
	if err != nil {
		return nil, fmt.Errorf("there is no mailbox called %q — there is %s",
			named, mailboxList(boxes))
	}
	if boxes[identity] == nil {
		return nil, fmt.Errorf("there is no Google sign-in for the %s on this server, so "+
			"there is no %s mailbox to read — there is %s", identity, identity,
			mailboxList(boxes))
	}
	return []google.Identity{identity}, nil
}

func mailboxList(boxes google.Mailboxes) string {
	names := []string{}
	for _, identity := range boxes.Which() {
		names = append(names, string(identity))
	}
	if len(names) == 0 {
		return "none on this server"
	}
	return list(names)
}

func MailSearchText(messages []google.Message, zone *time.Location) string {
	var b strings.Builder
	for _, message := range messages {
		b.WriteString(mailBlock(message, zone))
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func mailBlock(message google.Message, zone *time.Location) string {
	var b strings.Builder
	fmt.Fprintf(&b, "<message id=%q mailbox=%q>\n", message.ID, message.Mailbox)
	fmt.Fprintf(&b, "%s\n", mailWhen(message, zone))
	if from := oneLine(message.From); from != "" {
		fmt.Fprintf(&b, "from: %s\n", from)
	}
	if to := oneLine(message.To); to != "" {
		fmt.Fprintf(&b, "to: %s\n", to)
	}
	subject := oneLine(message.Subject)
	if subject == "" {
		subject = "(no subject)"
	}
	fmt.Fprintf(&b, "%s\n%s\n", subject, message.Link())
	if snippet := clip(oneLine(message.Snippet), MailSnippetChars); snippet != "" {
		fmt.Fprintf(&b, "%s\n", snippet)
	}
	b.WriteString("</message>\n")
	return b.String()
}

func MailReadText(full google.Full, zone *time.Location) string {
	var b strings.Builder
	fmt.Fprintf(&b, "<message id=%q mailbox=%q>\n", full.ID, full.Mailbox)
	fmt.Fprintf(&b, "%s\n", mailWhen(full.Message, zone))
	for _, line := range [][2]string{
		{"from", full.From}, {"to", full.To}, {"cc", full.Cc}, {"reply-to", full.ReplyTo},
	} {
		if value := oneLine(line[1]); value != "" {
			fmt.Fprintf(&b, "%s: %s\n", line[0], value)
		}
	}
	subject := oneLine(full.Subject)
	if subject == "" {
		subject = "(no subject)"
	}
	fmt.Fprintf(&b, "%s\n%s\n", subject, full.Link())
	if len(full.Attachments) > 0 {
		names := make([]string, 0, len(full.Attachments))
		for _, attachment := range full.Attachments {
			names = append(names, fmt.Sprintf("%s (%s)", attachment.Name, size(attachment.Size)))
		}
		fmt.Fprintf(&b, "attachments: %s\n", strings.Join(names, ", "))
	}
	body, note := google.Clip(full.Body, google.BodyChars)
	if strings.TrimSpace(body) == "" {
		body = "(this message has no readable body — it may be an attachment alone)"
	} else if full.FromHTML {
		note = strings.TrimSpace(note + " [read off the HTML part: there was no plain one]")
	}
	fmt.Fprintf(&b, "\n%s\n", body)
	if note != "" {
		fmt.Fprintf(&b, "%s\n", note)
	}
	b.WriteString("</message>")
	return b.String()
}

func mailWhen(message google.Message, zone *time.Location) string {
	if message.At.IsZero() {
		if raw := oneLine(message.DateRaw); raw != "" {
			return raw
		}
		return "(no date)"
	}
	return message.At.In(zone).Format(calendarTimeFormat)
}

const ErrNoMailSender = "this agent has no Google sign-in that can send from that mailbox"

func MailSendCall(ctx context.Context, senders google.Mailboxes, args json.RawMessage) string {
	var in schema.MailSendArgs
	if len(args) > 0 {
		if err := json.Unmarshal(args, &in); err != nil {
			return schema.Answer(schema.MailSendResult{Status: schema.StatusRefused,
				Reason: schema.ReasonBadArguments, Detail: err.Error()})
		}
	}
	return SendMail(ctx, senders, in)
}

func SendMail(ctx context.Context, senders google.Mailboxes, in schema.MailSendArgs) string {
	sender, out, fail := compose(ctx, senders, in)
	if fail.Status != "" {
		return schema.Answer(schema.MailSendResult{Status: fail.Status,
			Reason: fail.Reason, Detail: fail.Detail})
	}
	sent, err := sender.Send(ctx, out)
	if err != nil {
		return schema.Answer(schema.MailSendResult{Status: schema.StatusError,
			Reason: schema.ReasonProviderError, Detail: err.Error()})
	}
	return schema.Answer(schema.MailSendResult{Status: schema.StatusOK,
		ID: sent.ID, Thread: sent.ThreadID, From: sender.Account(),
		To: out.To, Cc: out.Cc, Subject: out.Subject})
}

const ErrNoMailDrafter = "this agent has no Google sign-in that can save drafts in that mailbox"

func MailDraftCall(ctx context.Context, drafters google.Mailboxes, args json.RawMessage) string {
	var in schema.MailDraftArgs
	if len(args) > 0 {
		if err := json.Unmarshal(args, &in); err != nil {
			return schema.Answer(schema.MailDraftResult{Status: schema.StatusRefused,
				Reason: schema.ReasonBadArguments, Detail: err.Error()})
		}
	}
	return DraftMail(ctx, drafters, in)
}

func DraftMail(ctx context.Context, drafters google.Mailboxes, in schema.MailDraftArgs) string {
	drafter, out, fail := compose(ctx, drafters, schema.MailSendArgs(in))
	if fail.Status != "" {
		if fail.Detail == ErrNoMailSender {
			fail.Detail = ErrNoMailDrafter
		}
		return schema.Answer(schema.MailDraftResult{Status: fail.Status,
			Reason: fail.Reason, Detail: fail.Detail})
	}
	drafted, err := drafter.Draft(ctx, out)
	if err != nil {
		return schema.Answer(schema.MailDraftResult{Status: schema.StatusError,
			Reason: schema.ReasonProviderError, Detail: err.Error()})
	}
	return schema.Answer(schema.MailDraftResult{Status: schema.StatusOK,
		ID: drafted.ID, Thread: drafted.Message.ThreadID, From: drafter.Account(),
		To: out.To, Cc: out.Cc, Subject: out.Subject})
}

type composeFailure struct{ Status, Reason, Detail string }

// compose checks a send or draft call and builds the email it names; a reply
// takes its thread, its In-Reply-To and References, and a null subject from the original.
func compose(ctx context.Context, boxes google.Mailboxes, in schema.MailSendArgs) (*google.Mail, google.Outgoing, composeFailure) {
	refuse := func(reason, detail string) (*google.Mail, google.Outgoing, composeFailure) {
		return nil, google.Outgoing{}, composeFailure{schema.StatusRefused, reason, detail}
	}
	to, body := oneLine(in.To), strings.TrimSpace(in.Body)
	switch {
	case to == "":
		return refuse(schema.ReasonNothingGiven, "`to` is empty")
	case body == "":
		return refuse(schema.ReasonNothingGiven, "`body` is empty")
	}
	replyTo := strings.TrimSpace(in.ReplyTo)
	subject := oneLine(in.Subject)
	if subject == "" && replyTo == "" {
		return refuse(schema.ReasonNothingGiven,
			"`subject` is empty, and there is no `reply_to` to take it from")
	}
	identity, err := senderIdentity(in.Mailbox)
	if err != nil {
		return refuse(schema.ReasonBadArguments, err.Error())
	}
	box := boxes[identity]
	if box == nil {
		return refuse(schema.ReasonNotOnThisServer, ErrNoMailSender)
	}

	out := google.Outgoing{To: to, Cc: oneLine(in.Cc), Subject: subject, Body: body}
	if replyTo != "" {
		original, err := box.OriginalOf(ctx, replyTo)
		if err != nil {
			if errors.Is(err, google.ErrNotFound) {
				return nil, google.Outgoing{}, composeFailure{Status: schema.StatusNotFound, Detail: err.Error()}
			}
			return nil, google.Outgoing{}, composeFailure{schema.StatusError,
				schema.ReasonProviderError, err.Error()}
		}
		out.ThreadID = original.ThreadID
		out.InReplyTo = original.MessageID
		out.References = strings.TrimSpace(original.References + " " + original.MessageID)
		if subject == "" {
			out.Subject = replySubject(original.Subject)
		}
	}
	return box, out, composeFailure{}
}

func senderIdentity(named string) (google.Identity, error) {
	name := strings.ToLower(strings.TrimSpace(named))
	if name == "" {
		return google.Owner, nil
	}
	return google.ParseIdentity(name)
}

func replySubject(original string) string {
	original = oneLine(original)
	if strings.HasPrefix(strings.ToLower(original), "re:") {
		return original
	}
	return "Re: " + original
}

func size(bytes int) string {
	switch {
	case bytes >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(bytes)/(1<<20))
	case bytes >= 1<<10:
		return fmt.Sprintf("%d KB", bytes/(1<<10))
	default:
		return fmt.Sprintf("%d bytes", bytes)
	}
}
