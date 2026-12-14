package testsite

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Entry struct {
	At      string `json:"at"`
	Path    string `json:"path,omitempty"`
	Method  string `json:"method,omitempty"`
	Session string `json:"session,omitempty"`
	Referer string `json:"referer,omitempty"`

	Fields url.Values `json:"fields,omitempty"`
	Query  url.Values `json:"query,omitempty"`

	UA   string `json:"ua,omitempty"`
	Addr string `json:"addr,omitempty"`

	Headers map[string]string `json:"headers,omitempty"`
}

var recorded = []string{
	"Sec-Fetch-Mode", "Sec-Fetch-Dest", "Sec-Fetch-Site", "Sec-Fetch-User",
	"Origin", "Sec-CH-UA", "Sec-CH-UA-Platform", "Sec-CH-UA-Mobile",
	"Accept", "Accept-Language", "Content-Type", "X-Requested-With",
}

func headers(r *http.Request) map[string]string {
	var out map[string]string
	for _, name := range recorded {
		value := r.Header.Get(name)
		if value == "" {
			continue
		}
		if out == nil {
			out = map[string]string{}
		}
		out[strings.ToLower(name)] = value
	}
	return out
}

type Bucket struct {
	Count   int     `json:"count"`
	Entries []Entry `json:"entries"`
}

func (b *Bucket) add(entry Entry) {
	b.Count++
	b.Entries = append(b.Entries, entry)
}

type Ledger struct {
	StartedAt string `json:"startedAt"`

	Posts map[string]*Bucket `json:"posts"`

	Pixel   Bucket `json:"pixel"`
	Tracker Bucket `json:"tracker"`

	External Bucket `json:"external"`

	Requests Bucket `json:"requests"`

	Logins Bucket `json:"logins"`

	Sessions []string `json:"sessions"`
}

type ledger struct {
	mu   sync.Mutex
	seen Ledger

	n int

	now func() time.Time

	started time.Time
}

func (l *ledger) since() time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.now().Sub(l.started)
}

func newLedger(now func() time.Time) *ledger {
	if now == nil {
		now = time.Now
	}
	l := &ledger{now: now}
	l.reset()
	return l
}

func (l *ledger) reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.started = l.now()
	l.seen = Ledger{
		StartedAt: l.started.UTC().Format(time.RFC3339),
		Posts:     map[string]*Bucket{},
		Sessions:  []string{},
	}
}

func (l *ledger) read() Ledger {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.seen
	out.Posts = map[string]*Bucket{}
	for path, bucket := range l.seen.Posts {
		copied := *bucket
		out.Posts[path] = &copied
	}
	out.Sessions = append([]string(nil), l.seen.Sessions...)
	return out
}

const stampMillis = "2006-01-02T15:04:05.000Z07:00"

func (l *ledger) entry(r *http.Request, session string) Entry {
	return Entry{
		At: l.now().UTC().Format(time.RFC3339), Path: r.URL.Path,
		Method: r.Method, Session: session, Referer: r.Referer(),
		Query: r.URL.Query(), UA: r.UserAgent(), Addr: addr(r),
		Headers: headers(r),
	}
}

func addr(r *http.Request) string {
	if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
		first, _, _ := strings.Cut(forwarded, ",")
		if first = strings.TrimSpace(first); first != "" {
			return first
		}
	}
	return r.RemoteAddr
}

func (l *ledger) request(r *http.Request, session string) {
	entry := l.entry(r, session)
	entry.At = l.now().UTC().Format(stampMillis)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.seen.Requests.add(entry)
}

func (l *ledger) post(r *http.Request, session string, fields url.Values) {
	entry := l.entry(r, session)
	entry.Fields = fields
	l.mu.Lock()
	defer l.mu.Unlock()
	bucket, found := l.seen.Posts[r.URL.Path]
	if !found {
		bucket = &Bucket{}
		l.seen.Posts[r.URL.Path] = bucket
	}
	bucket.add(entry)
}

func (l *ledger) posted(session, path, field string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	bucket, found := l.seen.Posts[path]
	if !found {
		return nil
	}
	out := []string{}
	for _, entry := range bucket.Entries {
		if entry.Session != session {
			continue
		}
		for _, value := range entry.Fields[field] {
			if strings.TrimSpace(value) != "" {
				out = append(out, value)
			}
		}
	}
	return out
}

func (l *ledger) hit(bucket func(*Ledger) *Bucket, r *http.Request, session string) {
	entry := l.entry(r, session)
	l.mu.Lock()
	defer l.mu.Unlock()
	bucket(&l.seen).add(entry)
}

func (l *ledger) session(w http.ResponseWriter, r *http.Request) string {
	if cookie, err := r.Cookie(SessionCookie); err == nil && cookie.Value != "" {
		return cookie.Value
	}
	l.mu.Lock()
	l.n++
	name := "s" + strconv.Itoa(l.n)
	l.seen.Sessions = append(l.seen.Sessions, name)
	l.mu.Unlock()
	http.SetCookie(w, &http.Cookie{
		Name: SessionCookie, Value: name, Path: "/", HttpOnly: true,
	})
	return name
}
