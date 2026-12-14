package whatsapp

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"unicode/utf8"

	"errata-agent/internal/notify"
)

type Error struct {
	Status  int
	Code    int
	Message string
}

func (e *Error) Error() string {
	if e.Code != 0 {
		return fmt.Sprintf("twilio answered %d: %s (%d)", e.Status, e.Message, e.Code)
	}
	return fmt.Sprintf("twilio answered %d: %s", e.Status, e.Message)
}

func (e *Error) Refusal() notify.Refusal {
	return notify.Refusal{Status: e.Status, Code: e.Code, Message: e.Message,
		Reason: Reason(e.Code, e.Message)}
}

// reasons names the Twilio codes plainly. They are reports, never instructions.
var reasons = map[int]string{
	63016: "WhatsApp's 24-hour window is closed: the owner has not written on WhatsApp in 24 hours",
	63015: "the owner's number has not joined the WhatsApp sandbox, or its sandbox session has ended",
}

func Reason(code int, message string) string {
	if reason, ok := reasons[code]; ok {
		return reason
	}
	if message = strings.TrimSpace(message); message != "" {
		return message
	}
	if code != 0 {
		return fmt.Sprintf("Twilio error %d", code)
	}
	return ""
}

func (e *Error) Permanent() bool {
	return e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden
}

func (c *Channel) Send(ctx context.Context, text, media string) (string, error) {
	if !c.On() {
		return "", fmt.Errorf("the WhatsApp channel is off: it needs %s and %s — or a %q "+
			"credential — and a public URL", EnvAccountSID, EnvAuthToken, IntegrationTwilio)
	}
	sid, token, _ := c.credentials()
	to := c.To()
	if to == "" {
		return "", fmt.Errorf("the owner profile has no phone, so there is nobody to text")
	}
	form := url.Values{
		"From": {c.from()},
		"To":   {to},
		"Body": {trim(text)},
	}
	if media = strings.TrimSpace(media); media != "" {
		form.Set("MediaUrl", media)
	}
	form.Set("StatusCallback", c.PublicAddress()+StatusPath)
	endpoint := fmt.Sprintf("%s/2010-04-01/Accounts/%s/Messages.json",
		c.apiURL(), url.PathEscape(sid))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint,
		strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.SetBasicAuth(sid, token)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := c.client().Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if res.StatusCode >= 300 {
		return "", refused(res.StatusCode, body)
	}
	var sent struct {
		SID string `json:"sid"`
	}
	_ = json.Unmarshal(body, &sent)
	return sent.SID, nil
}

func (c *Channel) Fetch(ctx context.Context, address string, most int64) ([]byte, string, error) {
	sid, token, source := c.credentials()
	if source == SourceNone {
		return nil, "", fmt.Errorf("there is no Twilio account to fetch that file under")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, "", err
	}
	req.SetBasicAuth(sid, token)
	res, err := c.client().Do(req)
	if err != nil {
		return nil, "", err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
		return nil, "", refused(res.StatusCode, body)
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

func refused(status int, body []byte) *Error {
	var answer struct {
		Message string `json:"message"`
		Code    int    `json:"code"`
	}
	if json.Unmarshal(body, &answer) == nil && answer.Message != "" {
		return &Error{Status: status, Code: answer.Code, Message: answer.Message}
	}
	return &Error{Status: status, Message: strings.TrimSpace(string(body[:min(len(body), 400)]))}
}

func trim(text string) string {
	text = strings.TrimSpace(text)
	if len(text) <= MaxBody {
		return text
	}
	keep := MaxBody - len("…")
	for keep > 0 && !utf8.RuneStart(text[keep]) {
		keep--
	}
	return strings.TrimRight(text[:keep], " \n\t") + "…"
}

const SignatureHeader = "X-Twilio-Signature"

func Signature(authToken, requestURL string, form url.Values) string {
	keys := make([]string, 0, len(form))
	for key := range form {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(requestURL)
	for _, key := range keys {
		for _, value := range form[key] {
			b.WriteString(key)
			b.WriteString(value)
		}
	}
	mac := hmac.New(sha1.New, []byte(authToken))
	mac.Write([]byte(b.String()))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func (c *Channel) Signed(signature, requestURL string, form url.Values) bool {
	_, token, source := c.credentials()
	if source == SourceNone || c.PublicAddress() == "" || signature == "" {
		return false
	}
	want := Signature(token, requestURL, form)
	return hmac.Equal([]byte(signature), []byte(want))
}

func (c *Channel) URLFor(r *http.Request) string {
	return c.PublicAddress() + r.URL.RequestURI()
}

func E164(phone string) string {
	digits := make([]rune, 0, len(phone))
	plus := false
	for index, r := range strings.TrimSpace(phone) {
		switch {
		case r == '+' && index == 0:
			plus = true
		case r >= '0' && r <= '9':
			digits = append(digits, r)
		}
	}
	if len(digits) == 0 {
		return ""
	}
	number := string(digits)
	if !plus && len(digits) == 10 {
		return "+1" + number
	}
	return "+" + number
}
