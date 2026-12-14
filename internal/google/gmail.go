package google

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"errata-agent/internal/store"
)

const DefaultGmailBase = "https://gmail.googleapis.com"

const MaxSearch = 20

const DefaultSearch = 10

func Served(asked int) (int, string) {
	switch {
	case asked <= 0:
		return DefaultSearch, ""
	case asked > MaxSearch:
		return MaxSearch, fmt.Sprintf(
			"[asked for %d messages, %d shown: %d is the most one search answers with]",
			asked, MaxSearch, MaxSearch)
	}
	return asked, ""
}

const BodyChars = 6000

type Mail struct{ Client *Client }

func (m *Mail) Identity() Identity { return m.Client.identityOr() }

func OpenMail(db *store.Store, identity Identity) (*Mail, bool) {
	credential, found := Stored(db, identity)
	if !found || !credential.Has(ScopeGmailReadonly) {
		return nil, false
	}
	client, found := Open(db, identity)
	if !found {
		return nil, false
	}
	return &Mail{Client: client}, true
}

type Mailboxes map[Identity]*Mail

func OpenMailboxes(db *store.Store) Mailboxes {
	out := Mailboxes{}
	for _, identity := range Identities {
		if mail, found := OpenMail(db, identity); found {
			out[identity] = mail
		}
	}
	return out
}

func (m Mailboxes) Which() []Identity {
	out := make([]Identity, 0, len(m))
	for _, identity := range Identities {
		if m[identity] != nil {
			out = append(out, identity)
		}
	}
	return out
}

func (m Mailboxes) Only() (Identity, bool) {
	which := m.Which()
	if len(which) == 1 {
		return which[0], true
	}
	return "", false
}

type Message struct {
	ID       string
	ThreadID string

	Mailbox Identity
	From    string
	To      string
	Subject string

	At      time.Time
	DateRaw string
	Snippet string
}

func (m Message) Link() string {
	return "https://mail.google.com/mail/u/0/#all/" + m.ID
}

type Attachment struct {
	Name string
	MIME string
	Size int
}

type Full struct {
	Message

	Body string

	FromHTML    bool
	Attachments []Attachment
	Cc          string
	ReplyTo     string
}

type listResponse struct {
	Messages []struct {
		ID       string `json:"id"`
		ThreadID string `json:"threadId"`
	} `json:"messages"`
	ResultSizeEstimate int `json:"resultSizeEstimate"`
}

type messageResponse struct {
	ID           string    `json:"id"`
	ThreadID     string    `json:"threadId"`
	Snippet      string    `json:"snippet"`
	InternalDate string    `json:"internalDate"`
	Payload      *bodyPart `json:"payload"`
}

type bodyPart struct {
	PartID   string `json:"partId"`
	MimeType string `json:"mimeType"`
	Filename string `json:"filename"`
	Headers  []struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	} `json:"headers"`
	Body struct {
		Size         int    `json:"size"`
		Data         string `json:"data"`
		AttachmentID string `json:"attachmentId"`
	} `json:"body"`
	Parts []bodyPart `json:"parts"`
}

func (p *bodyPart) header(name string) string {
	if p == nil {
		return ""
	}
	for _, h := range p.Headers {
		if strings.EqualFold(h.Name, name) {
			return strings.TrimSpace(h.Value)
		}
	}
	return ""
}

func (m *Mail) Search(ctx context.Context, q string, max int) ([]Message, error) {
	if m == nil || m.Client == nil {
		return nil, errors.New("there is no mailbox to search")
	}

	max, _ = Served(max)
	query := url.Values{"maxResults": {strconv.Itoa(max)}}
	if text := strings.TrimSpace(q); text != "" {
		query.Set("q", text)
	}
	var listed listResponse
	if err := m.get(ctx, "/gmail/v1/users/me/messages", query, &listed); err != nil {
		return nil, err
	}
	out := make([]Message, 0, len(listed.Messages))
	for _, hit := range listed.Messages {
		one, err := m.metadata(ctx, hit.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, one)
	}
	SortMessages(out)
	return out, nil
}

var metadataHeaders = []string{"From", "To", "Date", "Subject"}

func (m *Mail) metadata(ctx context.Context, id string) (Message, error) {
	query := url.Values{"format": {"metadata"}}
	for _, name := range metadataHeaders {
		query.Add("metadataHeaders", name)
	}
	var answer messageResponse
	if err := m.get(ctx, "/gmail/v1/users/me/messages/"+url.PathEscape(id),
		query, &answer); err != nil {
		return Message{}, err
	}
	return m.message(answer), nil
}

func (m *Mail) Read(ctx context.Context, id string) (Full, error) {
	if m == nil || m.Client == nil {
		return Full{}, errors.New("there is no mailbox to read")
	}
	if strings.TrimSpace(id) == "" {
		return Full{}, errors.New("a message id is needed to read one")
	}
	var answer messageResponse
	if err := m.get(ctx, "/gmail/v1/users/me/messages/"+url.PathEscape(strings.TrimSpace(id)),
		url.Values{"format": {"full"}}, &answer); err != nil {
		return Full{}, err
	}
	full := Full{Message: m.message(answer)}
	full.Cc = answer.Payload.header("Cc")
	full.ReplyTo = answer.Payload.header("Reply-To")
	full.Body, full.FromHTML = bodyOf(answer.Payload)
	full.Attachments = attachmentsOf(answer.Payload)
	return full, nil
}

func (m *Mail) message(answer messageResponse) Message {
	return Message{
		ID: answer.ID, ThreadID: answer.ThreadID, Mailbox: m.Identity(),
		From: answer.Payload.header("From"), To: answer.Payload.header("To"),
		Subject: answer.Payload.header("Subject"),
		DateRaw: answer.Payload.header("Date"),
		At:      arrivedAt(answer.InternalDate),
		Snippet: html.UnescapeString(strings.TrimSpace(answer.Snippet)),
	}
}

func (m *Mail) get(ctx context.Context, path string, query url.Values, out any) error {
	return m.Client.getAt(ctx, m.Client.gmailBase(), path, query, out)
}

func arrivedAt(raw string) time.Time {
	ms, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || ms <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms).UTC()
}

func SortMessages(out []Message) {
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].At.Equal(out[j].At) {
			return out[i].At.After(out[j].At)
		}
		return out[i].ID < out[j].ID
	})
}

func (m Mailboxes) SearchAll(ctx context.Context, which []Identity, q string,
	max int) ([]Message, int, []error) {

	out := []Message{}
	problems := []error{}
	for _, identity := range which {
		mailbox := m[identity]
		if mailbox == nil {
			continue
		}
		found, err := mailbox.Search(ctx, q, max)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		out = append(out, found...)
	}
	SortMessages(out)

	found := len(out)
	if max > 0 && found > max {
		out = out[:max]
	}
	return out, found, problems
}

func bodyOf(part *bodyPart) (string, bool) {
	if text := firstPart(part, "text/plain"); text != "" {
		return collapse(text), false
	}
	if markup := firstPart(part, "text/html"); markup != "" {
		return collapse(TextFromHTML(markup)), true
	}
	return "", false
}

func firstPart(part *bodyPart, mime string) string {
	if part == nil {
		return ""
	}
	if part.Filename == "" && strings.EqualFold(baseMIME(part.MimeType), mime) {
		if decoded := decodeBody(part.Body.Data); decoded != "" {
			return decoded
		}
	}
	for i := range part.Parts {
		if found := firstPart(&part.Parts[i], mime); found != "" {
			return found
		}
	}
	return ""
}

func attachmentsOf(part *bodyPart) []Attachment {
	out := []Attachment{}
	var walk func(*bodyPart)
	walk = func(p *bodyPart) {
		if p == nil {
			return
		}
		if name := strings.TrimSpace(p.Filename); name != "" {
			out = append(out, Attachment{
				Name: name, MIME: baseMIME(p.MimeType), Size: p.Body.Size,
			})
		}
		for i := range p.Parts {
			walk(&p.Parts[i])
		}
	}
	walk(part)
	return out
}

func baseMIME(mime string) string {
	return strings.ToLower(strings.TrimSpace(strings.SplitN(mime, ";", 2)[0]))
}

func decodeBody(data string) string {
	raw := strings.TrimSpace(data)
	if raw == "" {
		return ""
	}
	if decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(raw, "=")); err == nil {
		return string(decoded)
	}
	if decoded, err := base64.URLEncoding.DecodeString(raw); err == nil {
		return string(decoded)
	}
	return ""
}

var (
	notWords = []*regexp.Regexp{
		regexp.MustCompile(`(?is)<head\b[^>]*>.*?</head\s*>`),
		regexp.MustCompile(`(?is)<script\b[^>]*>.*?</script\s*>`),
		regexp.MustCompile(`(?is)<style\b[^>]*>.*?</style\s*>`),
	}

	breaks = regexp.MustCompile(`(?i)<\s*/?\s*(br|p|div|tr|li|h[1-6]|table|blockquote)\b[^>]*>`)

	comments = regexp.MustCompile(`(?s)<!--.*?-->`)
	anyTag   = regexp.MustCompile(`(?s)<[^>]*>`)

	blankRun = regexp.MustCompile(`\n{3,}`)
	spaceRun = regexp.MustCompile(`[ \t\x{00a0}]+`)
)

func TextFromHTML(markup string) string {
	text := markup
	for _, block := range notWords {
		text = block.ReplaceAllString(text, "\n")
	}
	text = comments.ReplaceAllString(text, "")
	text = breaks.ReplaceAllString(text, "\n")
	text = anyTag.ReplaceAllString(text, "")
	text = html.UnescapeString(text)
	return collapse(text)
}

func collapse(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = spaceRun.ReplaceAllString(text, " ")
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimSpace(line)
	}
	text = blankRun.ReplaceAllString(strings.Join(lines, "\n"), "\n\n")
	return strings.TrimSpace(text)
}

func Clip(body string, n int) (string, string) {
	runes := []rune(body)
	if len(runes) <= n {
		return body, ""
	}
	return string(runes[:n]), fmt.Sprintf(
		"[clipped: %d of %d characters shown]", n, len(runes))
}

func OpenMailSender(db *store.Store, identity Identity) (*Mail, bool) {
	credential, found := Stored(db, identity)
	if !found || !credential.Has(ScopeGmailSend) {
		return nil, false
	}
	client, found := Open(db, identity)
	if !found {
		return nil, false
	}
	return &Mail{Client: client}, true
}

func OpenMailSenders(db *store.Store) Mailboxes {
	out := Mailboxes{}
	for _, identity := range Identities {
		if mail, found := OpenMailSender(db, identity); found {
			out[identity] = mail
		}
	}
	return out
}

// OpenMailDrafter opens identity's mailbox for saving drafts, which needs the
// compose grant; a send grant alone does not cover drafts.
func OpenMailDrafter(db *store.Store, identity Identity) (*Mail, bool) {
	credential, found := Stored(db, identity)
	if !found || !credential.Has(ScopeGmailCompose) {
		return nil, false
	}
	client, found := Open(db, identity)
	if !found {
		return nil, false
	}
	return &Mail{Client: client}, true
}

func OpenMailDrafters(db *store.Store) Mailboxes {
	out := Mailboxes{}
	for _, identity := range Identities {
		if mail, found := OpenMailDrafter(db, identity); found {
			out[identity] = mail
		}
	}
	return out
}

func (m *Mail) Account() string { return m.Client.Credential.Account }

type Outgoing struct {
	To      string
	Cc      string
	Subject string
	Body    string

	InReplyTo  string
	References string
	ThreadID   string
}

type Sent struct {
	ID       string `json:"id"`
	ThreadID string `json:"threadId"`
}

type sendRequest struct {
	Raw      string `json:"raw"`
	ThreadID string `json:"threadId,omitempty"`
}

func (m *Mail) Send(ctx context.Context, mail Outgoing) (Sent, error) {
	var out Sent
	err := m.Client.post(ctx, m.Client.gmailBase(), "/gmail/v1/users/me/messages/send", nil,
		sendRequest{
			Raw:      base64.URLEncoding.EncodeToString([]byte(rfc822(mail))),
			ThreadID: mail.ThreadID,
		}, &out)
	if err != nil {
		return Sent{}, err
	}
	return out, nil
}

type Drafted struct {
	ID      string `json:"id"`
	Message Sent   `json:"message"`
}

type draftRequest struct {
	Message sendRequest `json:"message"`
}

func (m *Mail) Draft(ctx context.Context, mail Outgoing) (Drafted, error) {
	var out Drafted
	err := m.Client.post(ctx, m.Client.gmailBase(), "/gmail/v1/users/me/drafts", nil,
		draftRequest{Message: sendRequest{
			Raw:      base64.URLEncoding.EncodeToString([]byte(rfc822(mail))),
			ThreadID: mail.ThreadID,
		}}, &out)
	if err != nil {
		return Drafted{}, err
	}
	return out, nil
}

func rfc822(mail Outgoing) string {
	var b strings.Builder
	b.WriteString("To: " + header(mail.To) + "\r\n")
	if mail.Cc != "" {
		b.WriteString("Cc: " + header(mail.Cc) + "\r\n")
	}
	b.WriteString("Subject: " + header(mail.Subject) + "\r\n")
	if mail.InReplyTo != "" {
		b.WriteString("In-Reply-To: " + header(mail.InReplyTo) + "\r\n")
	}
	if mail.References != "" {
		b.WriteString("References: " + header(mail.References) + "\r\n")
	}
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: text/plain; charset=\"UTF-8\"\r\n")
	b.WriteString("\r\n")
	b.WriteString(strings.ReplaceAll(
		strings.ReplaceAll(mail.Body, "\r\n", "\n"), "\n", "\r\n"))
	return b.String()
}

func header(value string) string {
	value = strings.ReplaceAll(strings.ReplaceAll(value, "\r", " "), "\n", " ")
	return strings.TrimSpace(value)
}

// Original is the headers a reply threads onto: the thread it joins, the
// Message-ID a reply's In-Reply-To names, the References it extends, and the
// subject a reply with no subject of its own is built from.
type Original struct {
	ThreadID   string
	MessageID  string
	References string
	Subject    string
}

var originalHeaders = []string{"Message-ID", "References", "Subject"}

// OriginalOf fetches what a reply needs from the message it answers. Its error
// is ErrNotFound when id is not in this mailbox.
func (m *Mail) OriginalOf(ctx context.Context, id string) (Original, error) {
	query := url.Values{"format": {"metadata"}}
	for _, name := range originalHeaders {
		query.Add("metadataHeaders", name)
	}
	var answer messageResponse
	if err := m.get(ctx, "/gmail/v1/users/me/messages/"+url.PathEscape(id),
		query, &answer); err != nil {
		return Original{}, err
	}
	return Original{
		ThreadID:   answer.ThreadID,
		MessageID:  answer.Payload.header("Message-ID"),
		References: answer.Payload.header("References"),
		Subject:    answer.Payload.header("Subject"),
	}, nil
}
