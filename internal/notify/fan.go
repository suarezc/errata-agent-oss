package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"errata-agent/internal/store"
)

type Moment struct {
	Kind string

	TaskID string

	Goal string

	Body string

	Media string

	Channels []string
}

func (m Moment) Showing(media string) Moment { m.Media = media; return m }

func (m Moment) On(channels []string) Moment { m.Channels = channels; return m }

type Channel interface {
	Say(moment Moment)
}

type Sender interface {
	Deliver(moment Moment) error
}

type Reacted struct {
	On string

	MessageID string
}

type Reactor interface {
	React(ctx context.Context, kind, emoji, operation string) (Reacted, error)
}

var ErrNoChannel = errors.New("no channel here carries tapbacks")

var ErrNothingToReactTo = errors.New("the owner has sent nothing on this channel to react to")

var ErrNoTapbacks = errors.New("this chat takes no tapbacks")

const CancelledGoal = 100

func Cancelled(taskID, goal string) Moment {
	return Moment{
		Kind: KindCancelled, TaskID: taskID, Goal: goal,
	}
}

func VaultRequest(taskID, body string) Moment {
	return Moment{Kind: KindVaultRequest, TaskID: taskID, Body: body}
}

func Message(taskID, body string) Moment {
	return Moment{Kind: KindMessage, TaskID: taskID, Body: body}
}

func Scope(taskID, text string) Moment {
	return Moment{Kind: KindScope, TaskID: taskID, Body: text}
}

func PageLink(taskID, body string) Moment {
	return Moment{Kind: KindPageLink, TaskID: taskID, Body: body}
}

func Permanent(err error) bool {
	var shut interface{ Permanent() bool }
	if errors.As(err, &shut) {
		return shut.Permanent()
	}
	return false
}

type Fan struct {
	Channels []Channel

	Held func(moment Moment) bool

	Store *store.Store
}

var _ Channel = Fan{}

func (f Fan) Say(moment Moment) { _ = f.Said(moment) }

func (f Fan) Said(moment Moment) error { return f.Tell(moment).Err }

func (f Fan) Tell(moment Moment) Report {
	if f.Withheld(moment) {
		return Report{Held: true}
	}
	return f.Sent(moment)
}

func (f Fan) Withheld(moment Moment) bool {
	return f.Held != nil && f.Held(moment)
}

// Composer shows the owner a typing indicator while a message to them is being
// written. why is one of the Typing reasons.
type Composer interface {
	Compose(ctx context.Context, writing bool, why string)
}

func (f Fan) Compose(ctx context.Context, writing bool, why string) {
	for _, channel := range f.Channels {
		if composer, ok := channel.(Composer); ok {
			composer.Compose(ctx, writing, why)
		}
	}
}

const (
	TypingTellStreaming = "tell_streaming"
	TypingTellReceived  = "tell_received"
	TypingFilesSend     = "files_send"

	TypingDelivered  = "delivered"
	TypingNotSent    = "not_sent"
	TypingNoTell     = "no_tell"
	TypingCallFailed = "call_failed"
)

func (f Fan) React(ctx context.Context, kind, emoji, operation string) (Reacted, error) {
	for _, channel := range f.Channels {
		reactor, ok := channel.(Reactor)
		if !ok {
			continue
		}
		landed, err := reactor.React(ctx, kind, emoji, operation)
		if errors.Is(err, ErrNoChannel) {
			continue
		}
		return landed, err
	}
	return Reacted{}, ErrNoChannel
}

func (f Fan) Send(moment Moment) error { return f.Sent(moment).Err }

// Sent writes one channel.outbound event and one messages row per part, after
// every channel has tried it, whether or not any channel took it. A channel that is off is not tried and writes nothing.
func (f Fan) Sent(moment Moment) Report {
	var report Report
	for _, channel := range f.Channels {
		switch one := channel.(type) {
		case Carrier:
		case Sender:
			if err := one.Deliver(moment); err != nil && report.Err == nil {
				report.Err = err
			}
		default:
			channel.Say(moment)
		}
	}
	body := strings.TrimSpace(moment.Body)
	if body == "" {
		return report
	}
	targets, deliveries := f.targets(moment.Channels)
	stopped := map[string]int{}
	written := Parts(body, MaxBody)
	for index, text := range written {
		part := Part{Kind: moment.Kind, TaskID: moment.TaskID, Text: text,
			N: index + 1, Of: len(written)}
		if index == 0 {
			part.Media = moment.Media
		}
		carried, ids := []string{}, map[string]any{}
		for _, target := range targets {
			name := target.Name()
			if at := stopped[name]; at > 0 {
				f.failed(name, part, map[string]any{
					"reason": fmt.Sprintf("not attempted: part %d of %d failed to send", at, part.Of),
				})
				continue
			}
			got, err := target.Carry(context.Background(), part)
			if err != nil {
				stopped[name] = part.N
				refusal, _ := RefusalOf(err)
				failure := map[string]any{"error": err.Error()}
				if refusal.Status != 0 {
					failure["status"] = refusal.Status
				}
				if refusal.Code != 0 {
					failure["code"] = refusal.Code
				}
				if refusal.Message != "" {
					failure["message"] = refusal.Message
				}
				if refusal.Reason != "" {
					failure["reason"] = refusal.Reason
				}
				f.failed(name, part, failure)
				deliveries.refused(name, err, refusal)
				if report.Err == nil {
					report.Err = err
				}
				continue
			}
			carried = append(carried, name)
			ids[name] = got
		}
		f.outbound(part, carried, ids)
	}
	report.Deliveries = deliveries
	return report
}

// Carrier is a channel the Fan sends through one part at a time. It returns what
// the provider answered and writes no outbound row of its own.
type Carrier interface {
	Channel
	Name() string
	Ready() bool
	Carry(ctx context.Context, part Part) (map[string]any, error)
	Scrub(text string) string
}

type Part struct {
	Kind   string
	TaskID string
	Text   string
	Media  string
	N      int
	Of     int
}

type Refusal struct {
	Status  int
	Code    int
	Message string
	Reason  string
}

func RefusalOf(err error) (Refusal, bool) {
	var refused interface{ Refusal() Refusal }
	if errors.As(err, &refused) {
		return refused.Refusal(), true
	}
	return Refusal{}, false
}

const (
	DeliverySent    = "sent"
	DeliveryRefused = "refused"
	DeliveryOff     = "off"
	DeliveryUnknown = "unknown"
)

type Delivery struct {
	Channel string
	Status  string
	Code    int
	Detail  string
}

type Deliveries []Delivery

func (d Deliveries) refused(name string, err error, refusal Refusal) {
	for i := range d {
		if d[i].Channel != name {
			continue
		}
		d[i].Status, d[i].Code = DeliveryRefused, refusal.Code
		switch {
		case refusal.Reason != "":
			d[i].Detail = refusal.Reason
		case refusal.Message != "":
			d[i].Detail = refusal.Message
		default:
			d[i].Detail = err.Error()
		}
	}
}

type Report struct {
	Held       bool
	Deliveries Deliveries
	Err        error
}

func (f Fan) carriers() []Carrier {
	out := []Carrier{}
	for _, channel := range f.Channels {
		if carrier, ok := channel.(Carrier); ok {
			out = append(out, carrier)
		}
	}
	return out
}

func (f Fan) Carries(name string) bool {
	name = strings.ToLower(strings.TrimSpace(name))
	for _, carrier := range f.carriers() {
		if carrier.Name() == name {
			return true
		}
	}
	return false
}

func (f Fan) targets(named []string) ([]Carrier, Deliveries) {
	carriers := f.carriers()
	chosen := []Carrier{}
	deliveries := Deliveries{}
	if len(named) == 0 {
		if one := f.current(carriers); one != nil {
			named = []string{one.Name()}
		}
	}
	seen := map[string]bool{}
	for _, name := range named {
		name = strings.ToLower(strings.TrimSpace(name))
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		var found Carrier
		for _, carrier := range carriers {
			if carrier.Name() == name && (found == nil || !found.Ready() && carrier.Ready()) {
				found = carrier
			}
		}
		switch {
		case found == nil:
			deliveries = append(deliveries, Delivery{Channel: name, Status: DeliveryUnknown})
		case !found.Ready():
			deliveries = append(deliveries, Delivery{Channel: name, Status: DeliveryOff})
		default:
			chosen = append(chosen, found)
			deliveries = append(deliveries, Delivery{Channel: name, Status: DeliverySent})
		}
	}
	return chosen, deliveries
}

// current is where a moment that names no channel goes: the ready channel the
// owner last wrote on, else the first ready one, never all of them. With none ready it is the one the owner last wrote on, reported off.
func (f Fan) current(carriers []Carrier) Carrier {
	if len(carriers) == 0 {
		return nil
	}
	last := f.lastWrote(carriers)
	for _, carrier := range carriers {
		if carrier.Name() == last && carrier.Ready() {
			return carrier
		}
	}
	for _, carrier := range carriers {
		if carrier.Ready() {
			return carrier
		}
	}
	for _, carrier := range carriers {
		if carrier.Name() == last {
			return carrier
		}
	}
	return carriers[0]
}

const WroteEvents = 200

func (f Fan) lastWrote(carriers []Carrier) string {
	if f.Store == nil {
		return ""
	}
	events, err := f.Store.EventsOfType(EventInbound, WroteEvents)
	if err != nil {
		return ""
	}
	for _, event := range events {
		var payload struct {
			Channel string `json:"channel"`
		}
		if json.Unmarshal(event.Payload, &payload) != nil {
			continue
		}
		for _, carrier := range carriers {
			if carrier.Name() == payload.Channel {
				return payload.Channel
			}
		}
	}
	return ""
}

func (f Fan) scrub(text string) string {
	for _, carrier := range f.carriers() {
		text = carrier.Scrub(text)
	}
	return text
}

func (f Fan) scrubbed(payload map[string]any) map[string]any {
	safe := make(map[string]any, len(payload))
	for key, value := range payload {
		if text, ok := value.(string); ok {
			value = f.scrub(text)
		}
		safe[key] = value
	}
	return safe
}

func (f Fan) failed(name string, part Part, detail map[string]any) {
	if f.Store == nil {
		return
	}
	payload := map[string]any{
		"channel": name, "kind": part.Kind, "part": part.N, "parts": part.Of,
		"text": part.Text,
	}
	if part.TaskID != "" {
		payload["taskId"] = part.TaskID
	}
	for key, value := range detail {
		payload[key] = value
	}
	_ = f.Store.Append(EventFailed, store.EventIDs{TaskID: part.TaskID}, f.scrubbed(payload))
}

func (f Fan) outbound(part Part, carried []string, ids map[string]any) {
	if f.Store == nil {
		return
	}
	payload := map[string]any{
		"channels": carried, "kind": part.Kind, "taskId": part.TaskID,
		"chars": len([]rune(part.Text)), "text": part.Text, "part": part.N, "parts": part.Of,
	}
	if len(ids) > 0 {
		payload["delivery"] = ids
	}
	if links := LinksIn(part.Text); len(links) > 0 {
		payload["links"] = links
	}
	if strings.TrimSpace(part.Media) != "" {
		payload["media"] = true
	}
	_, _ = f.Store.AppendMessage(EventOutbound, store.EventIDs{TaskID: part.TaskID},
		f.scrubbed(payload), store.MessageInput{
			Channel: strings.Join(carried, ","), Author: store.AuthorAgent,
			Body: f.scrub(part.Text), TaskID: part.TaskID, Origin: store.OriginLive,
		})
}

const (
	EventInbound = "channel.inbound"

	EventOutbound = "channel.outbound"

	EventRefused = "channel.refused"

	EventFailed = "channel.failed"

	EventRead = "channel.read"

	EventDelivered = "channel.delivered"

	EventReaction = "channel.reaction"

	EventEdited = "channel.edited"

	EventRouted = "channel.routed"

	EventSkipped = "channel.skipped"

	EventMedia = "channel.media"

	EventTypingStarted = "channel.typing_started"

	EventTypingStopped = "channel.typing_stopped"
)

const (
	KindCancelled = "cancelled"
	KindAck       = "ack"
	KindReply     = "reply"

	KindVaultRequest = "vault_request"

	KindPageLink = "page_link"

	KindMessage = "message"

	KindScope = "scope"
)

const SnippetChars = 200

func Snippet(text string) string {
	trimmed := strings.TrimSpace(text)
	if len([]rune(trimmed)) <= SnippetChars {
		return trimmed
	}
	return string([]rune(trimmed)[:SnippetChars]) + "…"
}

var linkPattern = regexp.MustCompile(`https?://[^\s<>"')\]]+`)

func LinksIn(text string) []string {
	out, seen := []string{}, map[string]bool{}
	for _, link := range linkPattern.FindAllString(text, -1) {
		link = strings.TrimRight(link, ".,;:")
		if link == "" || seen[link] {
			continue
		}
		seen[link] = true
		out = append(out, link)
	}
	return out
}
