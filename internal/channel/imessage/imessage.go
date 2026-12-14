package imessage

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"errata-agent/internal/channel/whatsapp"
	"errata-agent/internal/notify"
	"errata-agent/internal/store"
)

const (
	EnvAPIKey        = "LINQ_API_KEY"
	EnvWebhookSecret = "LINQ_WEBHOOK_SECRET"
	EnvAPIURL        = "LINQ_API_URL"
	EnvService       = "LINQ_SERVICE"
)

const DefaultAPIURL = "https://api.linqapp.com"

const APIPath = "/api/partner/v3"

const Name = "imessage"

const Path = "/channels/linq/imessage"

const MaxBody = notify.MaxBody

const (
	EventInbound   = notify.EventInbound
	EventOutbound  = notify.EventOutbound
	EventRefused   = notify.EventRefused
	EventFailed    = notify.EventFailed
	EventRead      = notify.EventRead
	EventDelivered = notify.EventDelivered
	EventReaction  = notify.EventReaction
	EventEdited    = notify.EventEdited
	EventSkipped   = notify.EventSkipped

	EventTypingStarted = notify.EventTypingStarted
	EventTypingStopped = notify.EventTypingStopped
)

const (
	ByOwner = "owner"
	ByAgent = "agent"
)

const KindMessage = notify.KindMessage

type Channel struct {
	APIKey string

	Secret string

	Service string

	APIURL string

	Store *store.Store

	Client *http.Client

	Now func() time.Time

	mu    sync.Mutex
	taken map[string]bool
	older map[string]bool

	typing   sync.Mutex
	typingIn string
}

func FromEnv(db *store.Store) *Channel {
	return &Channel{
		APIKey:  env(EnvAPIKey),
		Secret:  env(EnvWebhookSecret),
		Service: env(EnvService),
		APIURL:  env(EnvAPIURL),
		Store:   db,
	}
}

func env(name string) string { return strings.TrimSpace(os.Getenv(name)) }

func (c *Channel) On() bool {
	return c != nil && c.key() != "" && c.secret() != ""
}

func (c *Channel) key() string {
	if c == nil {
		return ""
	}
	return strings.TrimSpace(c.APIKey)
}

func (c *Channel) secret() string {
	if c == nil {
		return ""
	}
	return strings.TrimSpace(c.Secret)
}

func (c *Channel) apiURL() string {
	if c.APIURL != "" {
		return strings.TrimRight(c.APIURL, "/")
	}
	return DefaultAPIURL
}

func (c *Channel) client() *http.Client {
	if c.Client != nil {
		return c.Client
	}
	return &http.Client{Timeout: 20 * time.Second}
}

func (c *Channel) now() time.Time {
	if c != nil && c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Channel) To() string {
	if c == nil || c.Store == nil {
		return ""
	}
	owner, err := c.Store.GetOwner()
	if err != nil {
		return ""
	}
	return whatsapp.E164(owner.Phone)
}

func (c *Channel) FromOwner(handle string) bool {
	to := c.To()
	if to == "" {
		return false
	}
	return whatsapp.E164(handle) == to
}

// Masked hides all but the last four characters of a handle, so a stranger's
// whole number or address is never written to a log or the record.
func Masked(handle string) string {
	handle = strings.TrimSpace(handle)
	if number := whatsapp.E164(handle); number != "" && !strings.Contains(handle, "@") {
		handle = number
	}
	runes := []rune(handle)
	if len(runes) <= 4 {
		return strings.Repeat("•", len(runes))
	}
	kept := 0
	if runes[0] == '+' {
		kept = 1
	}
	return string(runes[:kept]) + strings.Repeat("•", len(runes)-4-kept) +
		string(runes[len(runes)-4:])
}

func (c *Channel) Status() map[string]any {
	out := map[string]any{"on": c.On(), "webhook": Path}
	if c != nil {
		out["service"] = strings.TrimSpace(c.Service)
	}
	return out
}

var _ notify.Carrier = (*Channel)(nil)

func (c *Channel) Name() string { return Name }

func (c *Channel) Ready() bool { return c.On() && c.To() != "" }

func (c *Channel) Say(moment notify.Moment) { c.alone().Say(moment) }

func (c *Channel) Deliver(moment notify.Moment) error { return c.alone().Send(moment) }

func (c *Channel) alone() notify.Fan {
	if c == nil {
		return notify.Fan{}
	}
	return notify.Fan{Channels: []notify.Channel{c}, Store: c.Store}
}

func (c *Channel) Carry(ctx context.Context, part notify.Part) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	sent, err := c.Send(ctx, part.Text, part.Media)
	if err != nil {
		return nil, err
	}
	c.typed(ctx, notify.TypingDelivered)
	return map[string]any{
		"messageId": sent.MessageID, "chatId": sent.ChatID, "idempotencyKey": sent.Key,
	}, nil
}

func (c *Channel) Scrub(text string) string { return c.scrub(text) }

func (c *Channel) Refuse(payload map[string]any) {
	if payload == nil {
		payload = map[string]any{}
	}
	payload["channel"] = Name
	c.record(EventRefused, "", payload)
}

func (c *Channel) Record(eventType, taskID string, payload map[string]any) {
	if payload == nil {
		payload = map[string]any{}
	}
	payload["channel"] = Name
	c.record(eventType, taskID, payload)
}

func (c *Channel) record(eventType, taskID string, payload map[string]any) {
	if c == nil || c.Store == nil {
		return
	}
	_ = c.Store.Append(eventType, store.EventIDs{TaskID: taskID},
		scrubbedMap(payload, c.secrets()))
}

func scrubbedMap(payload map[string]any, secrets []string) map[string]any {
	safe := make(map[string]any, len(payload))
	for key, value := range payload {
		if text, ok := value.(string); ok {
			value = scrubbed(text, secrets)
		}
		safe[key] = value
	}
	return safe
}

func (c *Channel) scrub(text string) string { return scrubbed(text, c.secrets()) }

func (c *Channel) secrets() []string {
	if c == nil {
		return nil
	}
	out := []string{}
	for _, one := range []string{c.key(), c.secret()} {
		if one != "" {
			out = append(out, one)
		}
	}
	return out
}

func scrubbed(text string, secrets []string) string {
	for _, secret := range secrets {
		text = strings.ReplaceAll(text, secret, "[redacted]")
	}
	return text
}

const RememberedEvents = 200

func (c *Channel) Takes(id string) bool {
	if c == nil || strings.TrimSpace(id) == "" {
		return true
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.taken[id] || c.older[id] {
		return false
	}
	if c.taken == nil {
		c.taken = map[string]bool{}
	}
	if len(c.taken) >= RememberedEvents {
		c.older, c.taken = c.taken, map[string]bool{}
	}
	c.taken[id] = true
	return true
}

func (c *Channel) Seen(eventID string) bool {
	if c == nil || c.Store == nil || strings.TrimSpace(eventID) == "" {
		return false
	}
	for _, eventType := range []string{EventRead, EventDelivered, EventFailed,
		EventReaction, EventEdited, EventSkipped} {
		for _, event := range c.events(eventType) {
			if event.EventID == eventID {
				return true
			}
		}
	}
	return false
}

func (c *Channel) SeenMessage(messageID string) bool {
	if c == nil || c.Store == nil || strings.TrimSpace(messageID) == "" {
		return false
	}
	for _, event := range c.mine(EventInbound) {
		if event.SID == messageID {
			return true
		}
	}
	return false
}

type recorded struct {
	At int64

	Channel  string `json:"channel"`
	Delivery map[string]struct {
		MessageID string `json:"messageId"`
		ChatID    string `json:"chatId"`
	} `json:"delivery"`
	EventID   string `json:"eventId"`
	SID       string `json:"sid"`
	MessageID string `json:"messageId"`
	ChatID    string `json:"chatId"`
	Text      string `json:"text"`
	Service   string `json:"service"`
	Group     bool   `json:"group"`
}

func (c *Channel) events(eventType string) []recorded {
	if c == nil || c.Store == nil {
		return nil
	}
	found, err := c.Store.EventsOfType(eventType, RememberedEvents)
	if err != nil {
		return nil
	}
	out := make([]recorded, 0, len(found))
	for _, event := range found {
		var payload recorded
		if json.Unmarshal(event.Payload, &payload) != nil {
			continue
		}
		payload.At = event.ID
		if sent, ok := payload.Delivery[Name]; ok && payload.Channel == "" {
			payload.Channel, payload.MessageID, payload.ChatID = Name, sent.MessageID, sent.ChatID
		}
		out = append(out, payload)
	}
	return out
}

func (c *Channel) mine(eventType string) []recorded {
	out := []recorded{}
	for _, one := range c.events(eventType) {
		if one.Channel == Name {
			out = append(out, one)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At < out[j].At })
	return out
}

func (c *Channel) chat() string {
	rows := append(c.mine(EventOutbound), c.mine(EventInbound)...)
	rows = append(rows, c.mine(EventRead)...)
	sort.Slice(rows, func(i, j int) bool { return rows[i].At < rows[j].At })
	for index := len(rows) - 1; index >= 0; index-- {
		if chat := strings.TrimSpace(rows[index].ChatID); chat != "" {
			return chat
		}
	}
	return ""
}

func (c *Channel) LastFromOwner() (string, string) {
	rows := c.mine(EventInbound)
	for index := len(rows) - 1; index >= 0; index-- {
		if id := strings.TrimSpace(rows[index].SID); id != "" {
			return id, rows[index].Text
		}
	}
	return "", ""
}

func (c *Channel) Told(messageID string) string {
	messageID = strings.TrimSpace(messageID)
	if messageID == "" {
		return ""
	}
	for _, one := range c.mine(EventOutbound) {
		if one.MessageID == messageID {
			return one.Text
		}
	}
	for _, one := range c.mine(EventInbound) {
		if one.SID == messageID {
			return one.Text
		}
	}
	return ""
}

type Reached struct {
	EventID   string
	MessageID string
	ChatID    string
	Service   string
	Group     bool
}

func (c *Channel) Reading(ctx context.Context, in Reached) {
	if !c.On() || strings.TrimSpace(in.ChatID) == "" {
		return
	}
	payload := map[string]any{
		"chatId": in.ChatID, "eventId": in.EventID, "messageId": in.MessageID,
		"service": in.Service, "group": in.Group,
	}
	if in.Group {
		payload["reason"] = "a group chat is not marked read"
		c.Record(EventSkipped, "", payload)
		return
	}
	if !ReadsReceipts(in.Service) {
		payload["reason"] = "this chat's service carries no read receipts"
		c.Record(EventSkipped, "", payload)
		return
	}
	payload["by"] = ByAgent
	if err := c.MarkRead(ctx, in.ChatID); err != nil {
		payload["error"] = c.scrub(err.Error())
	}
	c.Record(EventRead, "", payload)
}

var _ notify.Composer = (*Channel)(nil)

func (c *Channel) Compose(ctx context.Context, writing bool, why string) {
	if !c.On() {
		return
	}
	if !writing {
		c.typed(ctx, why)
		return
	}
	chat := c.chat()
	if chat == "" || !ShowsTyping(c.serviceOf(chat)) {
		return
	}
	c.typing.Lock()
	if c.typingIn != "" {
		c.typing.Unlock()
		return
	}
	c.typingIn = chat
	c.typing.Unlock()
	payload := map[string]any{"chatId": chat, "why": why}
	if err := c.Typing(ctx, chat); err != nil {
		payload["error"] = c.scrub(err.Error())
	}
	c.Record(EventTypingStarted, "", payload)
}

// typed ends the indicator this channel started. A delivered message has
// already cleared it on Linq, so no stop is sent for one.
func (c *Channel) typed(ctx context.Context, why string) {
	c.typing.Lock()
	chat := c.typingIn
	c.typingIn = ""
	c.typing.Unlock()
	if chat == "" {
		return
	}
	payload := map[string]any{"chatId": chat, "why": why}
	if why != notify.TypingDelivered {
		if err := c.StopTyping(ctx, chat); err != nil {
			payload["error"] = c.scrub(err.Error())
		}
	}
	c.Record(EventTypingStopped, "", payload)
}

func (c *Channel) serviceOf(chatID string) string {
	chatID = strings.TrimSpace(chatID)
	if chatID == "" {
		return ""
	}
	for _, one := range c.chatRows() {
		if one.ChatID == chatID {
			return one.Service
		}
	}
	return ""
}

func (c *Channel) GroupChat(chatID string) bool {
	chatID = strings.TrimSpace(chatID)
	if chatID == "" {
		return false
	}
	for _, one := range c.chatRows() {
		if one.ChatID == chatID {
			return one.Group
		}
	}
	return false
}

func (c *Channel) chatRows() []recorded {
	rows := append(c.mine(EventRead), c.mine(EventSkipped)...)
	sort.Slice(rows, func(i, j int) bool { return rows[i].At > rows[j].At })
	return rows
}

func (c *Channel) noTapbacks(messageID string) string {
	for _, one := range c.chatRows() {
		if one.MessageID != messageID {
			continue
		}
		if one.Group {
			return "that message is in a group chat, and a group chat takes no tapbacks"
		}
		if !TakesTapbacks(one.Service) {
			return "that message came over " + one.Service + ", which carries no tapbacks"
		}
		return ""
	}
	return ""
}

var _ notify.Reactor = (*Channel)(nil)

func (c *Channel) React(ctx context.Context, kind, emoji, operation string) (notify.Reacted, error) {
	if !c.On() {
		return notify.Reacted{}, notify.ErrNoChannel
	}
	messageID, text := c.LastFromOwner()
	if messageID == "" {
		return notify.Reacted{}, notify.ErrNothingToReactTo
	}
	if why := c.noTapbacks(messageID); why != "" {
		return notify.Reacted{}, fmt.Errorf("%w: %s", notify.ErrNoTapbacks, why)
	}
	kind, emoji = tapback(kind, emoji)
	payload := map[string]any{
		"by": ByAgent, "messageId": messageID, "tapback": kind,
		"operation": operation,
	}
	if strings.TrimSpace(emoji) != "" {
		payload["emoji"] = emoji
	}
	if err := c.Tapback(ctx, messageID, kind, emoji, operation); err != nil {
		payload["error"] = c.scrub(err.Error())
		c.Record(EventReaction, "", payload)
		return notify.Reacted{}, err
	}
	c.Record(EventReaction, "", payload)
	return notify.Reacted{On: text, MessageID: messageID}, nil
}
