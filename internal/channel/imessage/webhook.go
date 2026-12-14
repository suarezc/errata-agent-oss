package imessage

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"errata-agent/internal/notify"
)

const (
	HeaderID        = "webhook-id"
	HeaderTimestamp = "webhook-timestamp"
	HeaderSignature = "webhook-signature"
)

const SecretPrefix = "whsec_"

const StampWindow = 5 * time.Minute

const WebhookVersion = "2026-02-03"

const (
	MessageReceived  = "message.received"
	MessageSent      = "message.sent"
	MessageDelivered = "message.delivered"
	MessageRead      = "message.read"
	MessageFailed    = "message.failed"
	MessageEdited    = "message.edited"
	ReactionAdded    = "reaction.added"
	ReactionRemoved  = "reaction.removed"
)

const (
	PartText    = "text"
	PartMedia   = "media"
	PartLink    = "link"
	PartApp     = "imessage_app"
	PartAppClip = "app_clip"
)

const (
	ServiceIMessage = "iMessage"
	ServiceRCS      = "RCS"
	ServiceSMS      = "SMS"
)

func ReadsReceipts(service string) bool {
	return !strings.EqualFold(strings.TrimSpace(service), ServiceSMS)
}

func TakesTapbacks(service string) bool {
	return !strings.EqualFold(strings.TrimSpace(service), ServiceSMS)
}

func ShowsTyping(service string) bool {
	service = strings.TrimSpace(service)
	return service == "" || strings.EqualFold(service, ServiceIMessage)
}

const (
	TapbackLove      = "love"
	TapbackLike      = "like"
	TapbackDislike   = "dislike"
	TapbackLaugh     = "laugh"
	TapbackEmphasize = "emphasize"
	TapbackQuestion  = "question"
	TapbackCustom    = "custom"
	TapbackSticker   = "sticker"
)

const (
	OperationAdd    = "add"
	OperationRemove = "remove"
)

func Tapbacks() []string {
	return []string{TapbackLove, TapbackLike, TapbackDislike, TapbackLaugh,
		TapbackEmphasize, TapbackQuestion}
}

func tapback(kind, emoji string) (string, string) {
	kind = strings.ToLower(strings.TrimSpace(kind))
	emoji = strings.TrimSpace(emoji)
	for _, one := range Tapbacks() {
		if one == kind {
			return kind, ""
		}
	}
	if emoji == "" {
		return kind, ""
	}
	return TapbackCustom, emoji
}

var ErrSignature = errors.New("the webhook signature does not match")

func (c *Channel) Verify(body []byte, header http.Header) error {
	secret := c.secret()
	if secret == "" {
		return ErrSignature
	}
	id := strings.TrimSpace(header.Get(HeaderID))
	stamp := strings.TrimSpace(header.Get(HeaderTimestamp))
	signature := strings.TrimSpace(header.Get(HeaderSignature))
	if id == "" || stamp == "" || signature == "" {
		return ErrSignature
	}
	seconds, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil {
		return ErrSignature
	}
	sent := time.Unix(seconds, 0)
	if age := c.now().Sub(sent); age > StampWindow || age < -StampWindow {
		return fmt.Errorf("the webhook is stamped %s away from now", age.Round(time.Second))
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, SecretPrefix))
	if err != nil {
		return ErrSignature
	}
	want := digest(key, id, stamp, body)
	for _, offered := range strings.Fields(signature) {
		value, ok := strings.CutPrefix(offered, "v1,")
		if ok && hmac.Equal([]byte(value), []byte(want)) {
			return nil
		}
	}
	return ErrSignature
}

func digest(key []byte, id, stamp string, body []byte) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + stamp + "."))
	mac.Write(body)
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// Sign returns the webhook headers Verify accepts for body under secret.
func Sign(secret, id string, at time.Time, body []byte) http.Header {
	stamp := strconv.FormatInt(at.Unix(), 10)
	key, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, SecretPrefix))
	header := http.Header{}
	header.Set(HeaderID, id)
	header.Set(HeaderTimestamp, stamp)
	header.Set(HeaderSignature, "v1,"+digest(key, id, stamp, body))
	return header
}

type Event struct {
	APIVersion string          `json:"api_version"`
	Version    string          `json:"webhook_version"`
	Type       string          `json:"event_type"`
	ID         string          `json:"event_id"`
	CreatedAt  string          `json:"created_at"`
	TraceID    string          `json:"trace_id"`
	PartnerID  string          `json:"partner_id"`
	Data       json.RawMessage `json:"data"`
}

func Parse(raw []byte) (Event, error) {
	var event Event
	if err := json.Unmarshal(raw, &event); err != nil {
		return Event{}, err
	}
	if strings.TrimSpace(event.Type) == "" {
		return Event{}, errors.New("the body names no event type")
	}
	return event, nil
}

type Media struct {
	URL      string
	MIME     string
	Filename string
	Bytes    int64
}

type Arrived struct {
	ChatID    string
	MessageID string
	From      string
	FromMe    bool
	Group     bool
	Service   string
	Text      string
	Media     []Media

	SentAt      string
	DeliveredAt string
	ReadAt      string
	FailedAt    string

	Code       int
	DetailCode int
	Reason     string
}

type handle struct {
	Handle  string `json:"handle"`
	IsMe    bool   `json:"is_me"`
	Service string `json:"service"`
	Status  string `json:"status"`
}

type part struct {
	Type     string `json:"type"`
	Value    string `json:"value,omitempty"`
	URL      string `json:"url,omitempty"`
	MIME     string `json:"mime_type,omitempty"`
	Filename string `json:"filename,omitempty"`
	Bytes    int64  `json:"size_bytes,omitempty"`

	Fallback string `json:"fallback_text,omitempty"`
	App      *struct {
		Name     string `json:"name"`
		BundleID string `json:"bundle_id"`
	} `json:"app,omitempty"`
	Layout *struct {
		Caption    string `json:"caption"`
		Subcaption string `json:"subcaption"`
	} `json:"layout,omitempty"`
}

func partLine(one part) string {
	said := []string{}
	if one.App != nil {
		said = append(said, pick(one.App.Name, one.App.BundleID))
	}
	if one.Layout != nil {
		said = append(said, pick(one.Layout.Caption), pick(one.Layout.Subcaption))
	}
	said = append(said, pick(one.Fallback), pick(one.Value))
	words := []string{}
	for _, word := range said {
		if word != "" {
			words = append(words, word)
		}
	}
	what := "a message part of a kind this build does not read"
	switch one.Type {
	case PartApp:
		what = "an app card"
	case PartAppClip:
		what = "an App Clip card"
	default:
		if kind := strings.TrimSpace(one.Type); kind != "" {
			what += ": " + kind
		}
	}
	if len(words) == 0 {
		return "[" + what + "]"
	}
	return "[" + what + ": " + strings.Join(words, " — ") + "]"
}

type messageData struct {
	Chat struct {
		ID      string `json:"id"`
		IsGroup bool   `json:"is_group"`
	} `json:"chat"`
	ID        string `json:"id"`
	Direction string `json:"direction"`
	Sender    handle `json:"sender_handle"`
	Parts     []part `json:"parts"`
	Service   string `json:"service"`

	ChatID     string `json:"chat_id"`
	From       string `json:"from"`
	FromHandle handle `json:"from_handle"`
	IsFromMe   bool   `json:"is_from_me"`
	IsGroup    bool   `json:"is_group"`
	MessageID  string `json:"message_id"`
	Inner      *inner `json:"message"`
	Part       *struct {
		Index int    `json:"index"`
		Text  string `json:"text"`
	} `json:"part"`
	EditedAt   string  `json:"edited_at"`
	Code       int     `json:"code"`
	DetailCode int     `json:"detail_code"`
	Reason     string  `json:"reason"`
	FailedAt   string  `json:"failed_at"`
	SentAt     string  `json:"sent_at"`
	Delivered  *string `json:"delivered_at"`
	Read       *string `json:"read_at"`
}

type inner struct {
	ID          string  `json:"id"`
	Parts       []part  `json:"parts"`
	SentAt      string  `json:"sent_at"`
	DeliveredAt *string `json:"delivered_at"`
	ReadAt      *string `json:"read_at"`
}

func (e Event) Message() (Arrived, error) {
	var in messageData
	if err := json.Unmarshal(e.Data, &in); err != nil {
		return Arrived{}, err
	}
	out := Arrived{
		ChatID: pick(in.Chat.ID, in.ChatID), MessageID: pick(in.ID, in.MessageID),
		From: pick(in.Sender.Handle, in.FromHandle.Handle, in.From),
		FromMe: in.Sender.IsMe || in.FromHandle.IsMe || in.IsFromMe ||
			in.Direction == "outbound",
		Group: in.Chat.IsGroup || in.IsGroup, Service: in.Service,
		SentAt: in.SentAt, Code: in.Code, DetailCode: in.DetailCode,
		Reason: in.Reason, FailedAt: in.FailedAt,
		DeliveredAt: text(in.Delivered), ReadAt: text(in.Read),
	}
	parts := in.Parts
	if in.Inner != nil {
		if out.MessageID == "" {
			out.MessageID = in.Inner.ID
		}
		if len(parts) == 0 {
			parts = in.Inner.Parts
		}
		if out.SentAt == "" {
			out.SentAt = in.Inner.SentAt
		}
		if out.DeliveredAt == "" {
			out.DeliveredAt = text(in.Inner.DeliveredAt)
		}
		if out.ReadAt == "" {
			out.ReadAt = text(in.Inner.ReadAt)
		}
	}
	words := []string{}
	for _, one := range parts {
		switch one.Type {
		case PartText, PartLink:
			if value := strings.TrimSpace(one.Value); value != "" {
				words = append(words, value)
			}
		case PartMedia:
			if strings.TrimSpace(one.URL) == "" {
				continue
			}
			out.Media = append(out.Media, Media{URL: one.URL, MIME: one.MIME,
				Filename: one.Filename, Bytes: one.Bytes})
		default:
			words = append(words, partLine(one))
		}
	}
	out.Text = strings.Join(words, "\n")
	return out, nil
}

type Edit struct {
	ChatID    string
	MessageID string
	From      string
	FromMe    bool
	Group     bool
	Service   string
	PartIndex int
	Text      string
	At        string
}

func (e Event) Edit() (Edit, error) {
	var in messageData
	if err := json.Unmarshal(e.Data, &in); err != nil {
		return Edit{}, err
	}
	if in.Part == nil {
		return Edit{}, errors.New("the edit names no part")
	}
	return Edit{
		ChatID: pick(in.Chat.ID, in.ChatID), MessageID: pick(in.ID, in.MessageID),
		From: pick(in.Sender.Handle, in.FromHandle.Handle, in.From),
		FromMe: in.Sender.IsMe || in.FromHandle.IsMe || in.IsFromMe ||
			in.Direction == "outbound",
		Group: in.Chat.IsGroup || in.IsGroup, Service: in.Service,
		PartIndex: in.Part.Index, Text: strings.TrimSpace(in.Part.Text),
		At: in.EditedAt,
	}, nil
}

func EditLine(edit Edit, was string) string {
	head := "Edited message: " + strconv.Quote(notify.Snippet(edit.Text))
	if target := strings.TrimSpace(was); target != "" {
		return head + " — it replaces " + strconv.Quote(notify.Snippet(target))
	}
	return head + " — it replaces an earlier message"
}

type Tapback struct {
	ChatID    string
	MessageID string
	PartIndex int
	Kind      string
	Emoji     string
	FromMe    bool
	From      string
	Service   string
	At        string
	Sticker   bool
}

type reactionData struct {
	ChatID      string `json:"chat_id"`
	MessageID   string `json:"message_id"`
	PartIndex   int    `json:"part_index"`
	Type        string `json:"reaction_type"`
	CustomEmoji string `json:"custom_emoji"`
	IsFromMe    bool   `json:"is_from_me"`
	From        string `json:"from"`
	FromHandle  handle `json:"from_handle"`
	Service     string `json:"service"`
	ReactedAt   string `json:"reacted_at"`
	Sticker     *struct {
		FileName string `json:"file_name"`
		MIME     string `json:"mime_type"`
		URL      string `json:"url"`
	} `json:"sticker"`
}

func (e Event) Tapback() (Tapback, error) {
	var in reactionData
	if err := json.Unmarshal(e.Data, &in); err != nil {
		return Tapback{}, err
	}
	return Tapback{
		ChatID: in.ChatID, MessageID: in.MessageID, PartIndex: in.PartIndex,
		Kind: in.Type, Emoji: in.CustomEmoji, FromMe: in.IsFromMe || in.FromHandle.IsMe,
		From: pick(in.FromHandle.Handle, in.From), Service: in.Service,
		At: in.ReactedAt, Sticker: in.Sticker != nil || in.Type == TapbackSticker,
	}, nil
}

func TapbackLine(back Tapback, added bool, on string) string {
	what := back.Kind
	if back.Kind == TapbackCustom && strings.TrimSpace(back.Emoji) != "" {
		what = back.Emoji
	}
	head := "Tapback: " + what
	if back.Sticker {
		head = "Sticker"
		if strings.TrimSpace(back.Emoji) != "" {
			head = "Sticker: " + back.Emoji
		}
	}
	if !added {
		head += " — taken off"
	}
	target := strings.TrimSpace(on)
	if target == "" {
		return head + " — on an earlier message"
	}
	return head + " — on " + strconv.Quote(notify.Snippet(target))
}

func pick(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func text(value *string) string {
	if value == nil {
		return ""
	}
	return strings.TrimSpace(*value)
}
