package vault

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"errata-agent/internal/store"
)

const (
	KindLogin   = "login"
	KindCard    = "card"
	KindAddress = "address"
	KindPhone   = "phone"
	KindSecret  = "secret"
)

// A secret keeps the site it fills on, and the other hosts the owner approved, beside
// its value. Neither is a field the owner is asked for.
const (
	SecretSite = "site"
	SecretAlso = "also"
)

const (
	EventRequested = "vault.requested"

	EventFilled = "vault.filled"

	EventRefused = "vault.refused"

	EventShown = "vault.shown"

	// EventRevealed is written when an ask page hands its browser the plain values.
	EventRevealed = "vault.revealed"
)

type FieldDef struct {
	Name string `json:"name"`

	Label string `json:"label"`

	Secret bool `json:"secret"`

	Opaque bool `json:"opaque"`

	Optional bool `json:"optional,omitempty"`

	Note string `json:"note,omitempty"`
}

type Shape struct {
	Kind string `json:"kind"`

	One  string `json:"one"`
	Many string `json:"many"`

	Named  string     `json:"named"`
	Fields []FieldDef `json:"fields"`
}

var Shapes = []Shape{
	{
		Kind: KindLogin, One: "login", Many: "Logins", Named: "its site and what tells it apart from the site's other logins",
		Fields: []FieldDef{
			{Name: "username", Label: "Username"},
			{Name: "password", Label: "Password", Secret: true},
		},
	},
	{
		Kind: KindCard, One: "card", Many: "Cards", Named: "the last four digits",
		Fields: []FieldDef{
			{Name: "number", Label: "Card number", Secret: true},
			{Name: "expiry", Label: "Expiry (MM/YY)"},
			{Name: "name", Label: "Name on the card"},
			{Name: "brand", Label: "Brand"},
			{Name: "billing_zip", Label: "Billing postal code"},
			{Name: "cvv", Label: "Security code", Secret: true, Opaque: true,
				Optional: true, Note: "Stored on this machine in plain text. With it, a copy " +
					"of the vault is a usable card — use a virtual card with a limit."},
		},
	},
	{
		Kind: KindAddress, One: "address", Many: "Addresses", Named: "a label",
		Fields: []FieldDef{
			{Name: "line1", Label: "Address line 1"},
			{Name: "line2", Label: "Address line 2"},
			{Name: "city", Label: "City"},
			{Name: "region", Label: "State or region"},
			{Name: "postal", Label: "Postal code"},
			{Name: "country", Label: "Country"},
		},
	},
	{
		Kind: KindPhone, One: "phone", Many: "Phones", Named: "a label",
		Fields: []FieldDef{
			{Name: "number", Label: "Phone number", Secret: true},
		},
	},
	{
		Kind: KindSecret, One: "secret", Many: "Secrets",
		Named: "what it is, as \"TSA Known Traveler Number\"",
		Fields: []FieldDef{
			{Name: "value", Label: "Value", Secret: true},
		},
	},
}

func ShapeOf(kind string) (Shape, bool) {
	for _, shape := range Shapes {
		if shape.Kind == strings.TrimSpace(strings.ToLower(kind)) {
			return shape, true
		}
	}
	return Shape{}, false
}

func FieldOf(kind, field string) (FieldDef, bool) {
	shape, found := ShapeOf(kind)
	if !found {
		return FieldDef{}, false
	}
	field = strings.TrimSpace(strings.ToLower(field))
	for _, def := range shape.Fields {
		if def.Name == field {
			return def, true
		}
	}
	return FieldDef{}, false
}

func Stored(kind, field string) bool {
	_, found := FieldOf(kind, field)
	return found
}

const maskRunes = "•·∙●◦‧⋅*"

func Key(kind, name string) string {
	var bare strings.Builder
	for _, r := range name {
		if strings.ContainsRune(maskRunes, r) {
			continue
		}
		bare.WriteRune(r)
	}
	cleaned := strings.Join(strings.Fields(bare.String()), " ")
	if strings.TrimSpace(strings.ToLower(kind)) != KindCard {
		return cleaned
	}
	if tail := trailingDigits(cleaned); len(tail) >= 4 {
		return tail[len(tail)-4:]
	}
	return cleaned
}

func trailingDigits(value string) string {
	runes := []rune(value)
	at := len(runes)
	for at > 0 && runes[at-1] >= '0' && runes[at-1] <= '9' {
		at--
	}
	return string(runes[at:])
}

// Has says whether a field is on file, on whatever site it fills on.
func (v *Vault) Has(kind, name, field string) bool {
	value, found := v.read(kind, name, field)
	return found && value != ""
}

func (v *Vault) Split(kind, name string, fields []string) (onFile, missing []string) {
	onFile, missing = []string{}, []string{}
	for _, field := range fields {
		if v.Has(kind, name, field) {
			onFile = append(onFile, field)
			continue
		}
		missing = append(missing, field)
	}
	return onFile, missing
}

type Vault struct {
	Store *store.Store

	Now func() time.Time

	mu       sync.Mutex
	requests map[string]*Request
}

func New(db *store.Store) *Vault { return &Vault{Store: db} }

func (v *Vault) now() time.Time {
	if v == nil || v.Now == nil {
		return time.Now()
	}
	return v.Now()
}

type Field struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	Value string `json:"value"`

	Plain string `json:"-"`
}

type View struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Name string `json:"name"`

	Line   string  `json:"line"`
	Fields []Field `json:"fields"`

	ReadOnly bool `json:"readOnly,omitempty"`
}

func (v *Vault) List() ([]View, error) { return v.listing(false) }

func (v *Vault) listing(plain bool) ([]View, error) {
	if v == nil || v.Store == nil {
		return nil, fmt.Errorf("no store to read the vault from")
	}
	out := []View{}
	accounts, err := v.Store.ListAccounts()
	if err != nil {
		return nil, err
	}
	for _, account := range accounts {
		if store.IsIntegration(account.Name) {
			continue
		}
		password := ""
		if plain {
			login, _, err := v.Store.NamedLogin(account.ID)
			if err != nil {
				return nil, err
			}
			password = login.Password
		}
		out = append(out, loginView(account.ID, account.Name, account.Host,
			account.Username, password, account.Also, plain))
	}
	items, err := v.Store.ListVaultItems()
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		fields, _, err := v.Store.VaultFields(item.Kind, item.Name)
		if err != nil {
			return nil, err
		}
		out = append(out, viewOf(item, fields, plain))
	}
	return out, nil
}

func loginView(id, name, host, username, password string, also []string, plain bool) View {
	secret := Field{Name: "password", Label: "Password", Value: dots(8)}
	if plain {
		secret.Plain = password
	}
	return View{
		ID: id, Kind: KindLogin, Name: name, Line: loginLine(name, username, host, also),
		Fields: []Field{
			{Name: "host", Label: "Site", Value: host},
			{Name: "username", Label: "Username", Value: username},
			secret,
		},
		ReadOnly: true,
	}
}

func loginLine(name, username, host string, also []string) string {
	line := fmt.Sprintf("%q", name)
	if username != "" && !strings.Contains(name, username) {
		line += " · " + username
	}
	return line + fillsOn(store.LoginSite(host), also)
}

// fillsOn is where a login or a secret fills, as its line in the list says it.
func fillsOn(site string, also []string) string {
	sites := []string{}
	if site != "" {
		sites = append(sites, site)
	}
	sites = append(sites, also...)
	if len(sites) == 0 {
		return ", fills on no site"
	}
	return ", fills on " + strings.Join(sites, ", ")
}

func viewOf(item store.VaultItem, fields map[string]string, plain bool) View {
	view := View{ID: item.ID, Kind: item.Kind, Name: item.Name}
	shape, known := ShapeOf(item.Kind)
	if !known {

		for _, name := range sorted(fields) {
			shown := Field{Name: name, Label: name, Value: dots(6)}
			if plain {
				shown.Plain = fields[name]
			}
			view.Fields = append(view.Fields, shown)
		}
		view.Line = item.Kind + " " + item.Name
		return view
	}
	for _, def := range shape.Fields {
		value, held := fields[def.Name]
		if item.Kind == KindCard && def.Name == ExpiryField {
			if expiry, on := ExpiryOf(fields); on {
				value, held = expiry.String(), true
			}
		}
		if !held {
			continue
		}
		shown := Field{
			Name: def.Name, Label: def.Label, Value: Mask(item.Kind, def.Name, value),
		}
		if plain && def.Secret {
			shown.Plain = value
		}
		view.Fields = append(view.Fields, shown)
	}
	view.Line = lineOf(item, fields)
	return view
}

func lineOf(item store.VaultItem, fields map[string]string) string {
	switch item.Kind {
	case KindCard:
		line := item.Name
		extra := []string{}
		if brand := strings.TrimSpace(fields["brand"]); brand != "" {
			extra = append(extra, brand)
		}
		if expiry, on := ExpiryOf(fields); on {
			extra = append(extra, "exp "+expiry.String())
		}
		if len(extra) > 0 {
			line += " (" + strings.Join(extra, ", ") + ")"
		}
		return line
	case KindPhone:
		return fmt.Sprintf("%q %s", item.Name, Mask(KindPhone, "number", fields["number"]))
	case KindSecret:
		return fmt.Sprintf("%q", item.Name) + fillsOn(store.LoginSite(fields[SecretSite]),
			store.SplitSites(fields[SecretAlso]))
	case KindAddress:
		where := []string{}
		for _, key := range []string{"city", "region", "country"} {
			if value := strings.TrimSpace(fields[key]); value != "" {
				where = append(where, value)
			}
		}
		if len(where) == 0 {
			return fmt.Sprintf("%q", item.Name)
		}
		return fmt.Sprintf("%q (%s)", item.Name, strings.Join(where, ", "))
	}
	return item.Kind + " " + item.Name
}

func (v *Vault) Tell() string {
	views, err := v.List()
	if err != nil {
		return "the vault could not be read: " + err.Error()
	}
	lines := []string{}
	for _, view := range views {
		lines = append(lines, view.Kind+" "+view.Line)
	}
	if len(lines) == 0 {
		return "the vault holds nothing"
	}
	return "The vault holds:\n" + strings.Join(lines, "\n")
}

func Mask(kind, field, value string) string {
	value = strings.TrimSpace(value)
	def, known := FieldOf(kind, field)
	if value == "" {
		return ""
	}
	if !known {
		return dots(6)
	}
	if !def.Secret {
		return value
	}
	if kind == KindPhone && field == "number" {
		return maskPhone(value)
	}
	if def.Opaque {

		return dots(3)
	}
	return "•••• " + last(value, 4)
}

func maskPhone(value string) string {
	digits := onlyDigits(value)
	if len(digits) < 5 {
		return dots(6)
	}
	country := ""
	if strings.HasPrefix(strings.TrimSpace(value), "+") {

		if len(digits) > 10 {
			country = "+" + digits[:len(digits)-10] + " "
		} else {
			country = "+"
		}
	}
	return country + "••• ••• " + last(digits, 4)
}

func Last4(number string) string {
	digits := onlyDigits(number)
	if len(digits) < 4 {
		return ""
	}
	return digits[len(digits)-4:]
}

func onlyDigits(value string) string {
	var b strings.Builder
	for _, r := range value {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func last(value string, n int) string {
	runes := []rune(value)
	if len(runes) <= n {
		return value
	}
	return string(runes[len(runes)-n:])
}

func dots(n int) string { return strings.Repeat("•", n) }

func sorted(fields map[string]string) []string {
	out := make([]string, 0, len(fields))
	for key := range fields {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

func (v *Vault) Put(kind, name string, values map[string]string) (store.VaultItem, error) {
	kind = strings.TrimSpace(strings.ToLower(kind))
	if _, known := ShapeOf(kind); !known || kind == KindLogin {
		return store.VaultItem{}, fmt.Errorf(
			"%q is not something the vault holds — a card, an address, a phone or a secret",
			kind)
	}

	if code := strings.TrimSpace(values["cvv"]); kind == KindCard && code != "" {
		if digits := onlyDigits(code); digits != code || len(digits) < 3 || len(digits) > 4 {
			return store.VaultItem{}, fmt.Errorf(
				"a security code is the 3 or 4 digits printed on the card")
		}
	}

	keep := map[string]string{}
	unknown := []string{}
	for _, field := range sorted(values) {
		if !Stored(kind, field) {
			unknown = append(unknown, fmt.Sprintf("%q", strings.TrimSpace(field)))
			continue
		}
		keep[field] = values[field]
	}
	if len(unknown) > 0 {
		shape, _ := ShapeOf(kind)
		return store.VaultItem{}, fmt.Errorf("a %s has no %s — its fields are %s",
			shape.One, strings.Join(unknown, ", "), strings.Join(fieldNames(shape), ", "))
	}

	drop := []string{}
	if kind == KindCard {
		dropped, err := canonicalExpiry(keep)
		if err != nil {
			return store.VaultItem{}, err
		}
		drop = dropped
	}

	name = Key(kind, name)
	if kind == KindCard {
		if digits := Last4(keep["number"]); digits != "" {
			name = digits
		}
	}
	if len(keep) == 0 {
		return store.VaultItem{}, fmt.Errorf("nothing in that can be stored")
	}
	return v.Store.SetVaultItem(kind, name, keep, drop...)
}

func canonicalExpiry(keep map[string]string) ([]string, error) {
	written, given := keep[ExpiryField]
	if !given {
		return nil, nil
	}
	delete(keep, ExpiryField)
	if strings.TrimSpace(written) == "" {
		return nil, nil
	}
	expiry, err := ParseExpiry(written)
	if err != nil {
		return nil, err
	}
	keep[ExpiryMonthField] = expiry.M()
	keep[ExpiryYearField] = expiry.YYYY()
	return []string{ExpiryField}, nil
}

func (v *Vault) Forget(id string) (store.VaultItem, error) {
	return v.Store.DeleteVaultItem(id)
}

func (v *Vault) Counts() map[string]int {
	out := map[string]int{}
	views, err := v.List()
	if err != nil {
		return out
	}
	for _, view := range views {
		out[view.Kind]++
	}
	return out
}
