package twiliostub

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const Path = "/2010-04-01/Accounts/"

const MediaPath = "/Media/"

const EnvAPIURL = "TWILIO_API_URL"

type Sent struct {
	Took bool `json:"took"`

	SID  string    `json:"sid"`
	To   string    `json:"to"`
	From string    `json:"from"`
	Body string    `json:"body"`
	At   time.Time `json:"at"`

	Media []string `json:"media,omitempty"`

	Account string `json:"account"`
	Auth    string `json:"auth"`
}

type Held struct {
	ContentType string
	Body        []byte
}

type Stub struct {
	mu       sync.Mutex
	sent     []Sent
	status   int
	body     string
	failFrom int
	calls    int
	now      func() time.Time
	held     map[string]Held

	account string
	token   string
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

func (s *Stub) Holds(name, contentType string, body []byte) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.held == nil {
		s.held = map[string]Held{}
	}
	s.held[name] = Held{ContentType: contentType, Body: body}
	return MediaPath + name
}

func (s *Stub) Under(account, token string) *Stub {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.account, s.token = account, token
	return s
}

func (s *Stub) FailFrom(n int) *Stub {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failFrom = n
	return s
}

func (s *Stub) Sent() []Sent {
	out := []Sent{}
	for _, said := range s.Asked() {
		if said.Took {
			out = append(out, said)
		}
	}
	return out
}

func (s *Stub) Asked() []Sent {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Sent(nil), s.sent...)
}

func (s *Stub) SentTo(to string) []Sent {
	want := digits(to)
	out := []Sent{}
	for _, said := range s.Sent() {
		if want == "" || digits(said.To) == want {
			out = append(out, said)
		}
	}
	return out
}

func (s *Stub) Since(n int) []Sent {
	all := s.Asked()
	if n >= 0 && n <= len(all) {
		all = all[n:]
	} else {
		all = nil
	}
	kept := []Sent{}
	for _, said := range all {
		if said.Took {
			kept = append(kept, said)
		}
	}
	return kept
}

func (s *Stub) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sent)
}

func Bodies(said []Sent) []string {
	out := make([]string, 0, len(said))
	for _, one := range said {
		if text := strings.TrimSpace(one.Body); text != "" {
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
	if r.Method != http.MethodPost || !strings.HasPrefix(r.URL.Path, Path) ||
		!strings.HasSuffix(r.URL.Path, "/Messages.json") {
		http.NotFound(w, r)
		return
	}
	_ = r.ParseForm()
	user, password, _ := r.BasicAuth()
	account := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, Path), "/Messages.json")

	s.mu.Lock()
	s.calls++
	status, body := s.status, s.body
	refused := s.failFrom > 0 && s.calls >= s.failFrom
	if refused {
		if status == http.StatusCreated {
			status = http.StatusBadRequest
		}
		if strings.TrimSpace(body) == "" {
			body = `{"code":63016,"message":"Failed to send freeform message","status":400}`
		}
	}
	sid := fmt.Sprintf("SM%032d", s.calls)
	at := time.Now()
	if s.now != nil {
		at = s.now()
	}
	s.sent = append(s.sent, Sent{
		Took: !refused && status < 300,
		SID:  sid, To: r.PostForm.Get("To"), From: r.PostForm.Get("From"),
		Body: r.PostForm.Get("Body"), Media: media(r.PostForm), At: at,
		Account: account, Auth: user + ":" + password,
	})
	s.mu.Unlock()

	if strings.TrimSpace(body) == "" {
		answer, _ := json.Marshal(map[string]any{"sid": sid, "status": "queued"})
		body = string(answer)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}

func (s *Stub) serveMedia(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	held, found := s.held[strings.TrimPrefix(r.URL.Path, MediaPath)]
	account, token := s.account, s.token
	s.mu.Unlock()

	if account != "" {
		user, password, ok := r.BasicAuth()
		if !ok || user != account || password != token {
			w.Header().Set("WWW-Authenticate", `Basic realm="twilio"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
	}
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

func media(form url.Values) []string {
	out := []string{}
	for _, address := range form["MediaUrl"] {
		if strings.TrimSpace(address) != "" {
			out = append(out, address)
		}
	}
	return out
}

func digits(number string) string {
	var b strings.Builder
	for _, r := range number {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}
