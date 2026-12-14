package runner

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"errata-agent/internal/model"
	"errata-agent/internal/notify"
	"errata-agent/internal/owner"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

const (
	TellTitle      = "Told the owner"
	TellTitleChars = 80
)

func (i *instruments) tell(ctx context.Context, call model.FunctionCall) (toolOutput, []model.Item, *stepFailure) {
	started := time.Now()
	in := schema.TellCall(call.Arguments)
	say := func(out schema.TellResult) (toolOutput, []model.Item, *stepFailure) {
		answer := schema.Answer(out)
		i.caller.Tool(i.eventIDs, call.Name, argumentsOf(call), answer, time.Since(started))
		return toolOutput{Output: answer}, nil, nil
	}
	sent := 0
	out := schema.TellResult{Status: schema.StatusOK}

	under := i.runner.Store.EntryUnder(i.task.ID)
	for at, one := range in.Messages {
		entry, went, stop := i.tellOne(at+1, one, in.Channels, under)
		out.Sent = append(out.Sent, entry)
		if stop {
			break
		}
		if went {
			sent++
		}
	}
	i.runner.Push.Compose(ctx, false, notify.TypingNotSent)
	switch {
	case sent > 0 && anyWound(out.Sent):
		out.Status = schema.StatusPartial
	case sent > 0:
	case wordless(out.Sent):

		out.Status, out.Reason = schema.StatusRefused, schema.ReasonNothingGiven
	default:
		out.Status = schema.StatusRefused
	}
	return say(out)
}

// tellOne sends one message. went is false when nothing was sent for it, and stop is
// true when the record refused the write.
func (i *instruments) tellOne(n int, one schema.TellMessage, channels []string,
	under string) (entry schema.TellSent, went, stop bool) {

	entry = schema.TellSent{N: n, Attach: one.Attach}
	if one.Text == "" {
		entry.Reason = TellNoWords
		return entry, false, false
	}

	text := i.runner.scrub(i.step.ID, one.Text)
	attached := i.runner.attached(i.task, i.step, one.Attach)
	entry.Attached, entry.Dropped = attached.How, attached.Dropped
	if attached.Picture != "" {
		entry.Shown = schema.No
		if i.seen(attached.Picture) {
			entry.Shown = schema.Yes
		}
	}
	if attached.Reason != "" {
		entry.Reason, entry.Detail = attached.Reason, attached.Detail
	}

	body := text
	kind := i.saidKind
	if kind == "" {
		kind = store.KindMessage
	}
	told, err := i.runner.Store.AddArtifact(store.ArtifactInput{
		TaskID: i.task.ID, EntryID: under, StepID: i.step.ID, Kind: kind,
		Title: toldTitle(text), Body: body,
		Meta: map[string]any{store.MetaTold: true},
	})
	if err != nil {
		entry.Reason, entry.Detail = schema.ReasonStoreError, err.Error()
		return entry, false, true
	}
	entry.Artifact, entry.Chars = told.ID, len(body)

	moment := notify.Message(i.task.ID, body).On(channels)

	undelivered := false
	report := i.runner.Push.Tell(moment.Showing(attached.Media))
	if report.Err != nil {
		entry.Reason, entry.Detail = TellSendFailed, report.Err.Error()
		undelivered = true
	}
	for _, one := range report.Deliveries {
		entry.Channels = append(entry.Channels, schema.TellChannel{
			Channel: one.Channel, Status: one.Status, Code: one.Code, Detail: one.Detail,
		})
	}

	_ = i.runner.Store.Tx(func(tx *store.Store) error {
		if undelivered {
			if err := tx.SetArtifactMeta(told.ID,
				map[string]any{store.MetaUndelivered: true}); err != nil {
				return err
			}
		}
		return tx.Append(EventStepTold, store.EventIDs{
			TaskID: i.task.ID, StepID: i.step.ID, ArtifactID: told.ID,
		}, entry)
	})
	return entry, true, false
}

func wordless(sent []schema.TellSent) bool {
	for _, one := range sent {
		if one.Reason != TellNoWords {
			return false
		}
	}
	return true
}

const (
	TellNoWords = "no_words"

	TellSendFailed = "send_failed"
)

func anyWound(sent []schema.TellSent) bool {
	for _, one := range sent {
		if one.Reason != "" {
			return true
		}
	}
	return false
}

func toldTitle(text string) string {
	first := oneLine(strings.SplitN(strings.TrimSpace(text), "\n", 2)[0])
	if first == "" {
		return TellTitle
	}
	return clipRunes(first, TellTitleChars)
}

type Attached struct {
	Media   string
	How     string
	Dropped string
	Reason  string
	Detail  string

	// Picture is the id of the artifact when it holds a picture.
	Picture string
}

const (
	TellNotOnRecord = "not_on_record"

	TellVaultTyped = "vault_typed"

	TellNothingToSend = "nothing_to_send"

	TellNoAddress = "no_address"

	TellShareFailed = "share_failed"
)

const (
	AttachedPicture = "picture"
	AttachedFile    = "file"
)

func (r *Runner) attached(task store.Task, step store.Step, id string) Attached {
	if strings.TrimSpace(id) == "" || r.Store == nil {
		return Attached{}
	}

	id = r.Store.ResolveID(strings.TrimSpace(id))
	artifact, err := r.Store.GetArtifact(id)
	if err != nil {
		return Attached{Dropped: id, Reason: TellNotOnRecord}
	}
	picture := ""
	if howAttached(artifact) == AttachedPicture {
		picture = artifact.ID
	}
	// The step that took the picture decides, so a worker's vault-filled page stays in.
	if r.vaultShot(artifact) {
		return Attached{Dropped: artifact.ID, Reason: TellVaultTyped, Picture: picture}
	}

	if !onDisk(r.Store.DataDir(), artifact) && strings.TrimSpace(artifact.Body) == "" {
		return Attached{Dropped: artifact.ID, Reason: TellNothingToSend, Picture: picture}
	}
	at, reason, detail := r.media(task, step, artifact)
	if reason != "" {
		return Attached{Dropped: artifact.ID, Reason: reason, Detail: detail, Picture: picture}
	}
	return Attached{Media: at, How: howAttached(artifact), Picture: picture}
}

// shown records that the model at this step, or on this channel, was handed the
// picture the artifact holds.
func (r *Runner) shown(task store.Task, step store.Step, artifactID, channel string) {
	if r.Store == nil || strings.TrimSpace(artifactID) == "" {
		return
	}
	_ = r.Store.Append(EventPictureShown, store.EventIDs{
		TaskID: task.ID, StepID: step.ID, ArtifactID: artifactID,
	}, map[string]any{"channel": channel})
}

// seen is whether this seat was handed the picture: on its channel, which outlives a
// step, or at its own step.
func (i *instruments) seen(artifactID string) bool {
	events, err := i.runner.Store.ArtifactEventsOfType(artifactID, EventPictureShown)
	if err != nil {
		return false
	}
	for _, event := range events {
		if event.StepID != nil && *event.StepID == i.step.ID {
			return true
		}
		var shown struct {
			Channel string `json:"channel"`
		}
		if i.channel != "" && json.Unmarshal(event.Payload, &shown) == nil &&
			shown.Channel == i.channel {
			return true
		}
	}
	return false
}

// media returns the carrier's short-lived address, because Linq and Twilio
// fetch it with no owner session. The owner's own link is private.
func (r *Runner) media(task store.Task, step store.Step, artifact store.Artifact) (string, string, string) {
	if owner.Base(r.Store) == "" {
		return "", TellNoAddress, ""
	}
	private, err := owner.Private(r.Store, artifact.ID, "")
	if err != nil {
		return "", TellShareFailed, err.Error()
	}
	carrier, err := owner.Carrier(r.Store, artifact.ID)
	if err != nil {
		return "", TellShareFailed, err.Error()
	}
	_ = r.Store.Append(notify.EventMedia, store.EventIDs{
		TaskID: task.ID, StepID: step.ID, ArtifactID: artifact.ID,
	}, map[string]any{"media": artifact.ID, "share": private.ID, "carrier": carrier.ID})
	if name, _ := artifact.Meta[MetaFileName].(string); strings.TrimSpace(name) != "" {
		return owner.ShareFileURL(r.Store, carrier.Key, name), "", ""
	}
	return owner.ShareRawURL(r.Store, carrier.Key), "", ""
}

func howAttached(artifact store.Artifact) string {
	contentType, _ := artifact.Meta["contentType"].(string)
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(contentType)), "image/") {
		return AttachedPicture
	}
	return AttachedFile
}
