package linqstub

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const Path = "/api/partner/v3"

const MediaPath = "/media/"

const EnvAPIURL = "LINQ_API_URL"

const SecretPrefix = "whsec_"

type Part struct {
	Type  string `json:"type"`
	Value string `json:"value,omitempty"`
	URL   string `json:"url,omitempty"`
}

type Sent struct {
	Took bool `json:"took"`

	ID     string `json:"id"`
	ChatID string `json:"chatId"`

	To   []string `json:"to,omitempty"`
	From string   `json:"from,omitempty"`

	Parts []Part `json:"parts"`

	ReplyTo string `json:"replyTo,omitempty"`

	Key string `json:"idempotencyKey,omitempty"`

	Auth string    `json:"auth"`
	At   time.Time `json:"at"`
}

func (s Sent) Text() string {
	words := []string{}
	for _, part := range s.Parts {
		if part.Type == "text" && strings.TrimSpace(part.Value) != "" {
			words = append(words, part.Value)
		}
	}
	return strings.Join(words, "\n")
}

func (s Sent) Media() []string {
	out := []string{}
	for _, part := range s.Parts {
		if part.Type == "media" && strings.TrimSpace(part.URL) != "" {
			out = append(out, part.URL)
		}
	}
	return out
}

type Reacted struct {
	MessageID string `json:"messageId"`
	Operation string `json:"operation"`
	Type      string `json:"type"`
	Emoji     string `json:"customEmoji,omitempty"`
	PartIndex int    `json:"partIndex"`
	Auth      string `json:"auth"`
}

type Read struct {
	ChatID string `json:"chatId"`
	Auth   string `json:"auth"`
}

type Typed struct {
	ChatID  string `json:"chatId"`
	Stopped bool   `json:"stopped"`
	Auth    string `json:"auth"`
}

type Held struct {
	ContentType string
	Body        []byte
}

type Stub struct {
	mu        sync.Mutex
	sent      []Sent
	reactions []Reacted
	reads     []Read
	typed     []Typed

	status   int
	body     string
	failFrom int
	calls    int

	token string
	now   func() time.Time
	held  map[string]Held
}

func New() *Stub { return &Stub{status: http.StatusCreated} }

func (s *Stub) At(now func() time.Time) *Stub {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = now
	return s
}

func (s *Stub) Answers(status int, body string) *Stub {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status, s.body = status, body
	return s
}

func (s *Stub) FailFrom(n int) *Stub {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failFrom = n
	return s
}

func (s *Stub) Token(token string) *Stub {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.token = token
	return s
}

func (s *Stub) Holds(name, contentType string, body []byte) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.held == nil {
		s.held = map[string]Held{}
	}
	s.held[name] = Held{ContentType: contentType, Body: body}
	return MediaPath + name
}

func (s *Stub) Asked() []Sent {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Sent(nil), s.sent...)
}

func (s *Stub) Sent() []Sent {
	out := []Sent{}
	for _, one := range s.Asked() {
		if one.Took {
			out = append(out, one)
		}
	}
	return out
}

func (s *Stub) Reactions() []Reacted {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Reacted(nil), s.reactions...)
}

func (s *Stub) Reads() []Read {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Read(nil), s.reads...)
}

func (s *Stub) Typed() []Typed {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Typed(nil), s.typed...)
}

func Bodies(sent []Sent) []string {
	out := make([]string, 0, len(sent))
	for _, one := range sent {
		if text := strings.TrimSpace(one.Text()); text != "" {
			out = append(out, text)
		}
	}
	return out
}

func (s *Stub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, MediaPath) {
		s.serveMedia(w, r)
		return
	}
	rest, ok := strings.CutPrefix(r.URL.Path, Path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	auth := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer"))
	if !s.allowed(auth) {
		s.refuse(w, http.StatusUnauthorized, 2004,
			"Unauthorized - missing or invalid authentication token")
		return
	}
	switch {
	case r.Method == http.MethodPost && rest == "/messages":
		s.send(w, r, "", true)
	case r.Method == http.MethodPost && strings.HasPrefix(rest, "/chats/") &&
		strings.HasSuffix(rest, "/messages"):
		s.send(w, r, chatIn(rest, "/messages"), false)
	case r.Method == http.MethodPost && strings.HasPrefix(rest, "/chats/") &&
		strings.HasSuffix(rest, "/read"):
		s.markRead(w, r, chatIn(rest, "/read"))
	case r.Method == http.MethodPost && strings.HasPrefix(rest, "/chats/") &&
		strings.HasSuffix(rest, "/typing"):
		s.typing(w, r, chatIn(rest, "/typing"), false)
	case r.Method == http.MethodDelete && strings.HasPrefix(rest, "/chats/") &&
		strings.HasSuffix(rest, "/typing"):
		s.typing(w, r, chatIn(rest, "/typing"), true)
	case r.Method == http.MethodPost && strings.HasPrefix(rest, "/messages/") &&
		strings.HasSuffix(rest, "/reactions"):
		s.react(w, r, strings.TrimSuffix(strings.TrimPrefix(rest, "/messages/"), "/reactions"))
	default:
		http.NotFound(w, r)
	}
}

func chatIn(rest, suffix string) string {
	return strings.TrimSuffix(strings.TrimPrefix(rest, "/chats/"), suffix)
}

func (s *Stub) allowed(auth string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.token == "" || auth == s.token
}

type sendBody struct {
	To      []string `json:"to"`
	From    string   `json:"from"`
	Message struct {
		Parts   []Part `json:"parts"`
		ReplyTo *struct {
			MessageID string `json:"message_id"`
			PartIndex int    `json:"part_index"`
		} `json:"reply_to"`
		PreferredService string `json:"preferred_service"`
		IdempotencyKey   string `json:"idempotency_key"`
	} `json:"message"`
}

func (s *Stub) send(w http.ResponseWriter, r *http.Request, chatID string, opening bool) {
	var in sendBody
	_ = json.NewDecoder(r.Body).Decode(&in)

	s.mu.Lock()
	s.calls++
	status, body := s.status, s.body
	refused := s.failFrom > 0 && s.calls >= s.failFrom
	if refused {
		if status == http.StatusCreated {
			status = http.StatusBadRequest
		}
	}
	id := fmt.Sprintf("00000000-0000-4000-8000-%012d", s.calls)
	if chatID == "" {
		chatID = fmt.Sprintf("11111111-0000-4000-8000-%012d", s.calls)
	}
	at := time.Now()
	if s.now != nil {
		at = s.now()
	}
	sent := Sent{
		Took: !refused && status < 300, ID: id, ChatID: chatID,
		To: in.To, From: in.From, Parts: in.Message.Parts, At: at,
		Key:  in.Message.IdempotencyKey,
		Auth: strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer")),
	}
	if in.Message.ReplyTo != nil {
		sent.ReplyTo = in.Message.ReplyTo.MessageID
	}
	s.sent = append(s.sent, sent)
	s.mu.Unlock()

	if refused && strings.TrimSpace(body) == "" {
		s.refuse(w, status, 4001, "Message could not be delivered")
		return
	}
	if strings.TrimSpace(body) != "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
		return
	}
	answer := map[string]any{"chat_id": chatID, "message": map[string]any{
		"id": id, "created_at": at.UTC().Format(time.RFC3339),
		"delivery_status": "pending", "parts": in.Message.Parts,
	}}
	if opening {
		answer["from"] = "+12025551234"
		answer["created_new_chat"] = true
		answer["is_group"] = false
		answer["from_selection"] = map[string]any{
			"reason": "new_best_number", "reused_existing_chat": false,
		}
	}
	s.answer(w, status, answer)
}

func (s *Stub) markRead(w http.ResponseWriter, r *http.Request, chatID string) {
	s.mu.Lock()
	s.reads = append(s.reads, Read{ChatID: chatID, Auth: bearer(r)})
	s.mu.Unlock()
	s.answer(w, http.StatusOK, map[string]any{"success": true})
}

func (s *Stub) typing(w http.ResponseWriter, r *http.Request, chatID string, stopped bool) {
	s.mu.Lock()
	s.typed = append(s.typed, Typed{ChatID: chatID, Stopped: stopped, Auth: bearer(r)})
	s.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

type reactBody struct {
	Operation   string `json:"operation"`
	Type        string `json:"type"`
	CustomEmoji string `json:"custom_emoji"`
	PartIndex   int    `json:"part_index"`
}

func (s *Stub) react(w http.ResponseWriter, r *http.Request, messageID string) {
	var in reactBody
	_ = json.NewDecoder(r.Body).Decode(&in)
	s.mu.Lock()
	s.calls++
	refused := s.failFrom > 0 && s.calls >= s.failFrom
	s.reactions = append(s.reactions, Reacted{
		MessageID: messageID, Operation: in.Operation, Type: in.Type,
		Emoji: in.CustomEmoji, PartIndex: in.PartIndex, Auth: bearer(r),
	})
	s.mu.Unlock()
	if refused {
		s.refuse(w, http.StatusNotFound, 2002,
			"The requested message does not exist or you lack permission")
		return
	}
	s.answer(w, http.StatusOK, map[string]any{
		"message": "Reaction processed", "status": "accepted", "trace_id": "trace",
	})
}

func bearer(r *http.Request) string {
	return strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer"))
}

func (s *Stub) answer(w http.ResponseWriter, status int, body map[string]any) {
	raw, _ := json.Marshal(body)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

func (s *Stub) refuse(w http.ResponseWriter, status, code int, message string) {
	s.answer(w, status, map[string]any{
		"success": false,
		"error": map[string]any{
			"status": status, "code": code, "message": message,
			"doc_url": "https://docs.linqapp.com/channel/imessage/error/",
		},
		"trace_id": "trace",
	})
}

func (s *Stub) serveMedia(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	held, found := s.held[strings.TrimPrefix(r.URL.Path, MediaPath)]
	s.mu.Unlock()
	if !found {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", held.ContentType)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(held.Body)
}

func (s *Stub) Listen(addr string) (string, func(), error) {
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return "", nil, err
	}
	server := &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = server.Serve(listener) }()
	return "http://" + listener.Addr().String(), func() { _ = server.Close() }, nil
}

func Sign(secret, id string, at time.Time, body []byte) http.Header {
	stamp := strconv.FormatInt(at.Unix(), 10)
	key, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, SecretPrefix))
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + stamp + "."))
	mac.Write(body)
	header := http.Header{}
	header.Set("webhook-id", id)
	header.Set("webhook-timestamp", stamp)
	header.Set("webhook-signature", "v1,"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	return header
}

func Secret(raw string) string {
	return SecretPrefix + base64.StdEncoding.EncodeToString([]byte(raw))
}
