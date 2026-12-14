package imessage

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"errata-agent/internal/notify"
)

type Error struct {
	Status     int
	Code       int
	Message    string
	RetryAfter int
}

func (e *Error) Error() string {
	if e.Code != 0 {
		return fmt.Sprintf("linq answered %d: %s (%d)", e.Status, e.Message, e.Code)
	}
	return fmt.Sprintf("linq answered %d: %s", e.Status, e.Message)
}

func (e *Error) Refusal() notify.Refusal {
	return notify.Refusal{Status: e.Status, Code: e.Code, Message: e.Message}
}

func (e *Error) Permanent() bool {
	return e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden
}

type Delivery struct {
	ChatID    string
	MessageID string
	Key       string
}

func (c *Channel) Send(ctx context.Context, text, media string) (Delivery, error) {
	if !c.On() {
		return Delivery{}, fmt.Errorf("the iMessage channel is off: it needs %s and %s",
			EnvAPIKey, EnvWebhookSecret)
	}
	to := c.To()
	if to == "" {
		return Delivery{}, fmt.Errorf("the owner profile has no phone, so there is nobody to text")
	}
	parts := []part{}
	if words := strings.TrimSpace(text); words != "" {
		parts = append(parts, part{Type: PartText, Value: words})
	}
	if address := strings.TrimSpace(media); address != "" {
		parts = append(parts, part{Type: PartMedia, URL: address})
	}
	if len(parts) == 0 {
		return Delivery{}, fmt.Errorf("there was nothing to send")
	}
	key := onceKey()
	message := map[string]any{"parts": parts, "idempotency_key": key}
	if service := strings.TrimSpace(c.Service); service != "" {
		message["preferred_service"] = service
	}
	chat := c.chat()
	body := map[string]any{"message": message}
	path := "/messages"
	if chat != "" {
		path = "/chats/" + url.PathEscape(chat) + "/messages"
	} else {
		body["to"] = []string{to}
	}
	var answer struct {
		ChatID  string `json:"chat_id"`
		Message struct {
			ID string `json:"id"`
		} `json:"message"`
	}
	if err := c.call(ctx, http.MethodPost, path, body, &answer); err != nil {
		return Delivery{}, err
	}
	out := Delivery{ChatID: strings.TrimSpace(answer.ChatID),
		MessageID: answer.Message.ID, Key: key}
	if out.ChatID == "" {
		out.ChatID = chat
	}
	return out, nil
}

const KeyPrefix = "errata-"

func onceKey() string {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return KeyPrefix + strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return KeyPrefix + hex.EncodeToString(raw)
}

func (c *Channel) MarkRead(ctx context.Context, chatID string) error {
	if strings.TrimSpace(chatID) == "" {
		return fmt.Errorf("no chat was named to mark read")
	}
	return c.call(ctx, http.MethodPost,
		"/chats/"+url.PathEscape(chatID)+"/read", nil, nil)
}

func (c *Channel) Typing(ctx context.Context, chatID string) error {
	if strings.TrimSpace(chatID) == "" {
		return fmt.Errorf("no chat was named to type in")
	}
	return c.call(ctx, http.MethodPost,
		"/chats/"+url.PathEscape(chatID)+"/typing", nil, nil)
}

func (c *Channel) StopTyping(ctx context.Context, chatID string) error {
	if strings.TrimSpace(chatID) == "" {
		return fmt.Errorf("no chat was named to stop typing in")
	}
	return c.call(ctx, http.MethodDelete,
		"/chats/"+url.PathEscape(chatID)+"/typing", nil, nil)
}

func (c *Channel) Tapback(ctx context.Context, messageID, kind, emoji, operation string) error {
	if strings.TrimSpace(messageID) == "" {
		return fmt.Errorf("no message was named to react to")
	}
	body := map[string]any{"operation": operation, "type": kind}
	if kind == TapbackCustom {
		body["custom_emoji"] = emoji
	}
	return c.call(ctx, http.MethodPost,
		"/messages/"+url.PathEscape(messageID)+"/reactions", body, nil)
}

func (c *Channel) Fetch(ctx context.Context, address string, most int64) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, "", fmt.Errorf("%s: %s", Hidden(address), Hidden(err.Error()))
	}
	res, err := c.client().Do(req)
	if err != nil {
		var wound *url.Error
		if errors.As(err, &wound) && wound.Err != nil {
			err = wound.Err
		}
		return nil, "", fmt.Errorf("%s: %s", Hidden(address), Hidden(err.Error()))
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
		return nil, "", refusal(res.StatusCode, []byte(Hidden(string(raw))))
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, most+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(body)) > most {
		return nil, "", fmt.Errorf("that file is bigger than %d bytes", most)
	}
	return body, res.Header.Get("Content-Type"), nil
}

func (c *Channel) call(ctx context.Context, method, path string, body any, into any) error {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.apiURL()+APIPath+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.key())
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.client().Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 256<<10))
	if res.StatusCode >= 300 {
		return refusal(res.StatusCode, raw)
	}
	if into != nil && len(bytes.TrimSpace(raw)) > 0 {
		_ = json.Unmarshal(raw, into)
	}
	return nil
}

var addresses = regexp.MustCompile(`(?i)\b(?:https?|ftp)://[^\s"'<>]+`)

func Hidden(text string) string {
	return addresses.ReplaceAllStringFunc(text, func(one string) string {
		at := strings.IndexAny(one, "?#")
		if at < 0 {
			return one
		}
		return one[:at] + "?[redacted]"
	})
}

func refusal(status int, raw []byte) error {
	var answer struct {
		Error struct {
			Status     int    `json:"status"`
			Code       int    `json:"code"`
			Message    string `json:"message"`
			RetryAfter int    `json:"retry_after"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &answer) == nil && answer.Error.Message != "" {
		return &Error{Status: status, Code: answer.Error.Code,
			Message: answer.Error.Message, RetryAfter: answer.Error.RetryAfter}
	}
	return &Error{Status: status,
		Message: strings.TrimSpace(string(raw[:min(len(raw), 400)]))}
}

// Relay sends one request to Linq's partner API under this account's key and
// returns Linq's status and body as they came. path follows APIPath.
func (c *Channel) Relay(ctx context.Context, method, path string, body []byte) (int, []byte, error) {
	var reader io.Reader
	if len(body) > 0 {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.apiURL()+APIPath+path, reader)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.key())
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.client().Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 256<<10))
	return res.StatusCode, raw, err
}
