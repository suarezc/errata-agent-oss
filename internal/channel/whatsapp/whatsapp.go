package whatsapp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"errata-agent/internal/notify"
	"errata-agent/internal/store"
)

const (
	EnvAccountSID = "TWILIO_ACCOUNT_SID"
	EnvAuthToken  = "TWILIO_AUTH_TOKEN"
	EnvFrom       = "TWILIO_WHATSAPP_FROM"

	EnvAPIURL    = "TWILIO_API_URL"
	EnvPublicURL = "ERRATA_AGENT_PUBLIC_URL"
)

const IntegrationTwilio = store.IntegrationTwilio

const SettingPublicURL = "whatsapp.public_url"

const (
	SourceEnv   = "env"
	SourceVault = "vault"
	SourceNone  = "none"
)

const (
	DefaultFrom   = Prefix + "+14155238886"
	DefaultAPIURL = "https://api.twilio.com"
)

const Prefix = "whatsapp:"

const Path = "/channels/twilio/whatsapp"

const StatusPath = Path + "/status"

const MaxBody = notify.MaxBody

const Name = "whatsapp"

const (
	EventInbound  = notify.EventInbound
	EventOutbound = notify.EventOutbound
	EventRefused  = notify.EventRefused
	EventFailed   = notify.EventFailed

	EventDelivered = notify.EventDelivered
	EventRead      = notify.EventRead

	KindCancelled = notify.KindCancelled
	KindAck       = notify.KindAck
	KindReply     = notify.KindReply

	KindVaultRequest = notify.KindVaultRequest

	KindPageLink = notify.KindPageLink

	KindMessage = notify.KindMessage

	KindScope = notify.KindScope
)

type Channel struct {
	AccountSID string
	AuthToken  string

	From string

	APIURL string

	PublicURL string

	Store *store.Store

	Client *http.Client

	mu    sync.Mutex
	taken map[string]bool
}

func FromEnv(db *store.Store) *Channel {
	return &Channel{
		AccountSID: env(EnvAccountSID),
		AuthToken:  env(EnvAuthToken),
		From:       env(EnvFrom),
		APIURL:     env(EnvAPIURL),
		PublicURL:  strings.TrimRight(env(EnvPublicURL), "/"),
		Store:      db,
	}
}

func env(name string) string { return strings.TrimSpace(os.Getenv(name)) }

func (c *Channel) On() bool {
	if c == nil {
		return false
	}
	_, _, source := c.credentials()
	return source != SourceNone && c.PublicAddress() != ""
}

func (c *Channel) credentials() (string, string, string) {
	if c == nil {
		return "", "", SourceNone
	}
	if c.AccountSID != "" && c.AuthToken != "" {
		return c.AccountSID, c.AuthToken, SourceEnv
	}
	if c.Store == nil {
		return "", "", SourceNone
	}
	login, found, err := c.Store.NamedLogin(IntegrationTwilio)
	if err != nil || !found {
		return "", "", SourceNone
	}
	sid, token := strings.TrimSpace(login.Username), strings.TrimSpace(login.Password)
	if sid == "" || token == "" {
		return "", "", SourceNone
	}
	return sid, token, SourceVault
}

func (c *Channel) Credentials() (string, string, string) { return c.credentials() }

func (c *Channel) CredentialSource() string {
	_, _, source := c.credentials()
	return source
}

func (c *Channel) PublicAddress() string {
	if c == nil {
		return ""
	}
	if address := clean(c.PublicURL); address != "" {
		return address
	}
	if c.Store == nil {
		return ""
	}
	value, found, err := c.Store.Setting(SettingPublicURL)
	if err != nil || !found {
		return ""
	}
	return clean(value)
}

func clean(raw string) string {
	return strings.TrimRight(strings.TrimSpace(raw), "/")
}

func CleanPublicURL(raw string) (string, error) {
	address := clean(raw)
	parsed, err := url.Parse(address)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return "", fmt.Errorf("%q is not a public address: it has to be an https:// URL "+
			"with a host, like https://something.trycloudflare.com", raw)
	}
	return address, nil
}

func (c *Channel) To() string {
	if c == nil || c.Store == nil {
		return ""
	}
	owner, err := c.Store.GetOwner()
	if err != nil {
		return ""
	}
	number := E164(owner.Phone)
	if number == "" {
		return ""
	}
	return Prefix + number
}

func (c *Channel) FromOwner(from string) bool {
	to := c.To()
	if to == "" {
		return false
	}
	return address(from) == to
}

func address(raw string) string {
	trimmed := strings.TrimSpace(raw)
	scheme := ""
	if index := strings.Index(trimmed, ":"); index >= 0 {
		scheme, trimmed = strings.ToLower(trimmed[:index+1]), trimmed[index+1:]
	}
	number := E164(trimmed)
	if number == "" {
		return ""
	}
	return scheme + number
}

func (c *Channel) from() string {
	if c.From != "" {
		return c.From
	}
	return DefaultFrom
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
	return &http.Client{Timeout: 10 * time.Second}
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
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	sid, err := c.Send(ctx, plain(part.Text), part.Media)
	if err != nil {
		return nil, err
	}
	return map[string]any{"sid": sid}, nil
}

func (c *Channel) Scrub(text string) string { return c.scrub(text) }

func (c *Channel) Refuse(payload map[string]any) {
	c.record(EventRefused, "", payload)
}

func (c *Channel) Record(eventType, taskID string, payload map[string]any) {
	c.record(eventType, taskID, payload)
}

// Reported records what a Twilio status callback says of a message this record
// sent. A sid that no outbound row names belongs to another sender on the same
// account, and nothing is written for it.
func (c *Channel) Reported(form url.Values) string {
	sid := strings.TrimSpace(form.Get("MessageSid"))
	status := strings.ToLower(strings.TrimSpace(form.Get("MessageStatus")))
	eventType := ""
	switch status {
	case "delivered":
		eventType = EventDelivered
	case "read":
		eventType = EventRead
	case "failed", "undelivered":
		eventType = EventFailed
	default:
		return ""
	}
	told, found := c.told(sid)
	if !found {
		return ""
	}
	payload := map[string]any{
		"channel": Name, "sid": sid, "status": status, "outbound": told.event,
		"kind": told.Kind, "part": told.Part, "parts": told.Parts,
	}
	if told.TaskID != "" {
		payload["taskId"] = told.TaskID
	}
	if eventType == EventFailed {
		code, _ := strconv.Atoi(strings.TrimSpace(form.Get("ErrorCode")))
		message := strings.TrimSpace(form.Get("ErrorMessage"))
		if message == "" {
			message = strings.TrimSpace(form.Get("ChannelStatusMessage"))
		}
		payload["text"] = told.Text
		if code != 0 {
			payload["code"] = code
		}
		if message != "" {
			payload["message"] = message
		}
		if reason := Reason(code, message); reason != "" {
			payload["reason"] = reason
		}
	}
	c.record(eventType, told.TaskID, payload)
	return eventType
}

type toldPart struct {
	event int64

	SID      string `json:"sid"`
	Delivery struct {
		WhatsApp struct {
			SID string `json:"sid"`
		} `json:"whatsapp"`
	} `json:"delivery"`
	Kind   string `json:"kind"`
	TaskID string `json:"taskId"`
	Text   string `json:"text"`
	Part   int    `json:"part"`
	Parts  int    `json:"parts"`
}

const ToldEvents = 200

func (c *Channel) told(sid string) (toldPart, bool) {
	if c == nil || c.Store == nil || sid == "" {
		return toldPart{}, false
	}
	events, err := c.Store.EventsOfType(EventOutbound, ToldEvents)
	if err != nil {
		return toldPart{}, false
	}
	for _, event := range events {
		var one toldPart
		if json.Unmarshal(event.Payload, &one) != nil {
			continue
		}
		if one.Delivery.WhatsApp.SID != sid && one.SID != sid {
			continue
		}
		one.event = event.ID
		if one.TaskID == "" && event.TaskID != nil {
			one.TaskID = *event.TaskID
		}
		return one, true
	}
	return toldPart{}, false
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

func (c *Channel) Seen(sid string) bool {
	if c == nil || c.Store == nil || strings.TrimSpace(sid) == "" {
		return false
	}
	events, err := c.Store.EventsOfType(EventInbound, 200)
	if err != nil {
		return false
	}
	for _, event := range events {
		var payload struct {
			SID string `json:"sid"`
		}
		if json.Unmarshal(event.Payload, &payload) == nil && payload.SID == sid {
			return true
		}
	}
	return false
}

const TakenMessages = 200

func (c *Channel) Takes(sid string) bool {
	if c == nil || strings.TrimSpace(sid) == "" {
		return true
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.taken[sid] {
		return false
	}
	if c.taken == nil || len(c.taken) >= TakenMessages {
		c.taken = map[string]bool{}
	}
	c.taken[sid] = true
	return true
}

func (c *Channel) scrub(text string) string {
	return scrubbed(text, c.secrets())
}

func (c *Channel) secrets() []string {
	if c == nil {
		return nil
	}
	var out []string
	if c.AuthToken != "" {
		out = append(out, c.AuthToken)
	}
	if _, token, _ := c.credentials(); token != "" && token != c.AuthToken {
		out = append(out, token)
	}
	return out
}

func scrubbed(text string, secrets []string) string {
	for _, secret := range secrets {
		text = strings.ReplaceAll(text, secret, "[redacted]")
	}
	return text
}
