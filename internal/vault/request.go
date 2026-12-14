package vault

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"errata-agent/internal/store"
)

const KeyBytes = 16

const Window = 30 * time.Minute

const AskPath = "/vault/ask/"

type Request struct {
	ID   string
	Kind string
	Name string
	Site string
	// Username is the login's username the agent already had; the owner's own entry wins.
	Username string
	// Also is a host the login or the secret fills on once the owner approves it.
	Also   string
	Fields []string
	Why    string
	Show   bool
	TaskID string
	StepID string

	QuestionID string
	Created    time.Time
	Expires    time.Time

	key string

	used bool

	// revealed is set once the link has shown its stored values.
	revealed bool
}

func (r *Request) String() string {
	if r == nil {
		return "vault request (none)"
	}
	return fmt.Sprintf("vault request %s: %s %s, %s, for step %s",
		r.ID, r.Kind, r.Name, strings.Join(r.Fields, "+"), r.StepID)
}

func (r *Request) Link(base string) string {
	return strings.TrimRight(base, "/") + AskPath + r.key
}

type Ask struct {
	Kind string
	Name string
	// Site is the host a requested login or secret fills on; the owner is never asked it.
	Site     string
	Username string
	Also     string
	Fields   []string

	Why    string
	Show   bool
	TaskID string
	StepID string
}

func (v *Vault) Request(in Ask) (*Request, error) {
	kind := strings.TrimSpace(strings.ToLower(in.Kind))
	shape, known := ShapeOf(kind)
	if !known {
		return nil, fmt.Errorf(
			"%q is not something the owner can be asked for — a card, an address, a phone, "+
				"a login or a secret", in.Kind)
	}
	if err := checkFields(shape, in.Fields); err != nil {
		return nil, err
	}
	fields := orderFields(shape, in.Fields)
	also := ""
	if strings.TrimSpace(in.Also) != "" {
		if !IsBound(kind) {
			return nil, fmt.Errorf("only a login or a secret fills on a site, and this is a %s",
				shape.One)
		}
		if also = store.SiteHost(in.Also); also == "" {
			return nil, fmt.Errorf("%q does not read as a site", in.Also)
		}
	}
	if len(fields) == 0 && !in.Show && also == "" {
		return nil, fmt.Errorf("nothing was named to ask for: %s has %s",
			shape.One, strings.Join(fieldNames(shape), ", "))
	}
	if IsBound(kind) && !in.Show && strings.TrimSpace(in.Name) == "" {
		return nil, fmt.Errorf("a %s goes on file under a name, and this request "+
			"gives none in `name`", shape.One)
	}
	if kind == KindCard && !in.Show && Key(kind, in.Name) == "" && !hasField(fields, "number") {
		return nil, fmt.Errorf("a card goes on file under its last four digits, and this " +
			"request names no card in `name` and does not ask for its number")
	}
	if IsBound(kind) && !in.Show && also == "" && strings.TrimSpace(in.Site) == "" {
		return nil, fmt.Errorf("a %s fills on a site, and this request has no "+
			"`site` and no page open to take it from", shape.One)
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.sweep()

	// The latest ask on a step is what the step needs, so it rewrites the open link.
	if open := v.openFor(in.StepID); open != nil && open.Kind == kind {
		open.Name = Key(kind, in.Name)
		open.Site = strings.ToLower(strings.TrimSpace(in.Site))
		open.Username = strings.TrimSpace(in.Username)
		open.Also = also
		open.Fields = fields
		if why := strings.TrimSpace(in.Why); why != "" {
			open.Why = why
		}
		open.Show = in.Show
		return open, nil
	}

	raw := make([]byte, KeyBytes)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	name := make([]byte, 4)
	if _, err := rand.Read(name); err != nil {
		return nil, err
	}
	now := v.now()
	request := &Request{
		ID:       "vr" + hex.EncodeToString(name),
		Kind:     kind,
		Name:     Key(kind, in.Name),
		Site:     strings.ToLower(strings.TrimSpace(in.Site)),
		Username: strings.TrimSpace(in.Username),
		Also:     also,
		Fields:   fields,
		Why:      strings.TrimSpace(in.Why),
		Show:     in.Show,
		TaskID:   in.TaskID,
		StepID:   in.StepID,
		Created:  now,
		Expires:  now.Add(Window),
		key:      hex.EncodeToString(raw),
	}
	if v.requests == nil {
		v.requests = map[string]*Request{}
	}
	v.requests[request.key] = request
	return request, nil
}

func (v *Vault) Waiting(stepID string) (*Request, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.sweep()
	request := v.openFor(stepID)
	return request, request != nil
}

func (v *Vault) ByKey(key string) (*Request, bool) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, false
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.sweep()
	for held, request := range v.requests {
		if subtle.ConstantTimeCompare([]byte(held), []byte(key)) == 1 && !request.used {
			return request, true
		}
	}
	return nil, false
}

// TakeReveal reports whether the request may show its values, which it does
// once. A second ask for the same link's values is refused.
func (v *Vault) TakeReveal(request *Request) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if request == nil || request.revealed {
		return false
	}
	request.revealed = true
	return true
}

var ErrSpent = errors.New("no such request")

// ErrEmpty is a form that asked for fields and came back with none filled;
// the link stays open.
var ErrEmpty = errors.New("the form came back empty")

// AlsoField is the form value that approves a login or a secret to fill on its request's
// Also host.
const AlsoField = "also"

func (v *Vault) Answer(key string, values map[string]string) (*Request, []string, error) {
	request, found := v.ByKey(key)
	if !found {
		return nil, nil, ErrSpent
	}
	v.mu.Lock()
	if request.used {
		v.mu.Unlock()
		return nil, nil, ErrSpent
	}
	stored := map[string]string{}
	given := []string{}
	for _, field := range request.Fields {
		value := strings.TrimSpace(values[field])
		if value == "" {
			continue
		}
		given = append(given, field)
		stored[field] = value
	}
	approved := request.Also != "" && strings.EqualFold(strings.TrimSpace(values[AlsoField]), "yes")
	if approved {
		given = append(given, AlsoField)
	}
	if len(given) == 0 && len(request.Fields) > 0 {
		v.mu.Unlock()
		return request, nil, ErrEmpty
	}
	kind, name, site := request.Kind, request.Name, request.Site
	username := stored["username"]
	if username == "" {
		username = request.Username
	}
	v.mu.Unlock()
	filed := name
	if len(stored) > 0 {
		if kind == KindLogin {
			if _, err := v.Store.SetNamedAccount(name, site, username,
				stored["password"]); err != nil {
				return request, given, err
			}
		} else {
			kept, err := v.keep(kind, name, site, stored)
			if err != nil {
				return request, given, err
			}
			filed = kept
		}
	}
	if approved {
		if err := v.allow(kind, name, request.Also); err != nil {
			return request, given, err
		}
	}
	v.mu.Lock()
	if request.used {
		v.mu.Unlock()
		return nil, nil, ErrSpent
	}
	request.Name = filed
	request.used = true
	v.mu.Unlock()
	sort.Strings(given)
	return request, given, nil
}

// keep files what the owner sent and returns the name it went on file under; a secret
// goes on file with the site it fills on.
func (v *Vault) keep(kind, name, site string, stored map[string]string) (string, error) {
	if kind != KindSecret {
		if name == "" && kind != KindCard {
			label, err := v.unclaimed(kind, stored)
			if err != nil {
				return "", err
			}
			name = label
		}
		item, err := v.Put(kind, name, stored)
		return item.Name, err
	}
	site = store.SiteHost(site)
	if site == "" {
		return "", fmt.Errorf("a secret fills on a site, and this request names none")
	}
	fields := map[string]string{SecretSite: site}
	for field, value := range stored {
		fields[field] = value
	}
	item, err := v.Store.SetVaultItem(kind, name, fields)
	return item.Name, err
}

// unclaimed names a new address by its first line and a new phone by its last four
// digits. A label that a different item holds gets a number, as "1 Main St (2)", so
// the new values never overwrite that item.
func (v *Vault) unclaimed(kind string, sent map[string]string) (string, error) {
	label := ""
	if kind == KindPhone {
		label = Last4(sent["number"])
	}
	if shape, known := ShapeOf(kind); known && label == "" {
		for _, def := range shape.Fields {
			if label = Key(kind, sent[def.Name]); label != "" {
				break
			}
		}
	}
	if label == "" {
		return "", nil
	}
	for n := 1; ; n++ {
		name := label
		if n > 1 {
			name = fmt.Sprintf("%s (%d)", label, n)
		}
		held, found, err := v.Store.VaultFields(kind, name)
		if err != nil {
			return "", err
		}
		if !found || sameItem(kind, held, sent) {
			return name, nil
		}
	}
}

// sameItem says whether the held item has at least one of the sent fields and every
// one it has reads the same.
func sameItem(kind string, held, sent map[string]string) bool {
	shared := 0
	for field, value := range sent {
		was, on := held[field]
		if !on {
			continue
		}
		shared++
		if !strings.EqualFold(Key(kind, was), Key(kind, value)) &&
			!(field == "number" && onlyDigits(was) == onlyDigits(value)) {
			return false
		}
	}
	return shared > 0
}

// allow adds the host the owner approved a login or a secret to fill on.
func (v *Vault) allow(kind, name, host string) error {
	if kind == KindLogin {
		_, err := v.Store.AllowLoginOn(name, host)
		return err
	}
	bound := v.BoundTo(kind, name)
	if !bound.Found {
		return fmt.Errorf("no secret is on file as %s", name)
	}
	if host = store.SiteHost(host); host == "" {
		return fmt.Errorf("a secret needs a site to fill on")
	}
	if bound.FillsOn(host) {
		return nil
	}
	_, err := v.Store.SetVaultItem(kind, name, map[string]string{
		SecretAlso: strings.Join(append(bound.Also, host), ","),
	})
	return err
}

func (v *Vault) sweep() {
	now := v.now()
	for key, request := range v.requests {
		if now.Before(request.Expires) {
			continue
		}
		delete(v.requests, key)
	}
}

func (v *Vault) openFor(stepID string) *Request {
	if strings.TrimSpace(stepID) == "" {
		return nil
	}
	for _, request := range v.requests {
		if request.StepID == stepID && !request.used {
			return request
		}
	}
	return nil
}

func checkFields(shape Shape, asked []string) error {
	unknown := []string{}
	for _, field := range asked {
		if _, found := FieldOf(shape.Kind, field); !found {
			unknown = append(unknown, fmt.Sprintf("%q", strings.TrimSpace(field)))
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	return fmt.Errorf("a %s has no %s — its fields are %s",
		shape.One, strings.Join(unknown, ", "), strings.Join(fieldNames(shape), ", "))
}

func orderFields(shape Shape, asked []string) []string {
	want := map[string]bool{}
	for _, field := range asked {
		want[strings.TrimSpace(strings.ToLower(field))] = true
	}
	out := []string{}
	for _, def := range shape.Fields {
		if want[def.Name] {
			out = append(out, def.Name)
		}
	}
	return out
}

func fieldNames(shape Shape) []string {
	out := []string{}
	for _, def := range shape.Fields {
		out = append(out, def.Name)
	}
	return out
}

func hasField(fields []string, name string) bool {
	for _, field := range fields {
		if field == name {
			return true
		}
	}
	return false
}
