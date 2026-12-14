package parse

import (
	"encoding/json"
	"regexp"
	"strings"

	"errata-agent/internal/prompts/schema"
)

func SplitElement(element string) (name, role string) {
	element = strings.TrimSpace(element)
	words := strings.Fields(element)
	if len(words) < 2 {
		return strings.Trim(element, `"`), ""
	}
	last := strings.ToLower(words[len(words)-1])
	for _, known := range schema.LocatorRoles {
		if last == known {
			name = strings.Trim(strings.Join(words[:len(words)-1], " "), `"`)
			return name, known
		}
	}
	return strings.Trim(element, `"`), ""
}

func DescribeControl(name, role string) string {
	name = strings.TrimSpace(name)
	role = strings.TrimSpace(role)
	switch {
	case name == "":
		return role
	case role == "":
		return name
	default:
		return name + " " + role
	}
}

const (
	AddressID = "id"

	AddressName = "name"

	AddressTestID = "testid"

	AddressRef = "ref"
)

var AddressKinds = []string{AddressID, AddressName, AddressTestID, AddressRef}

type Address struct {
	Kind  string
	Value string
}

func (a Address) Given() bool { return a.Kind != "" && a.Value != "" }

func (a Address) String() string {
	if !a.Given() {
		return ""
	}
	return a.Kind + "=" + AddressValue(a.Value)
}

func AddressValue(value string) string {
	if strings.ContainsAny(value, " \t]\"") {
		encoded, err := json.Marshal(value)
		if err == nil {
			return string(encoded)
		}
	}
	return value
}

func ParseAddress(at string) (Address, string) {
	at = strings.TrimSpace(at)
	if at == "" {
		return Address{}, ""
	}

	if bareRef.MatchString(at) {
		return Address{Kind: AddressRef, Value: at}, ""
	}
	if bareID.MatchString(at) {
		return Address{Kind: AddressID, Value: at}, ""
	}
	kind, value, found := strings.Cut(at, "=")
	kind = strings.ToLower(strings.TrimSpace(kind))

	value = unquoteAddress(strings.TrimSpace(value))
	if !found || value == "" || !knownAddress(kind) {
		return Address{}, "`" + at + "` " + NotAnAddress + ": " + notAnAddressIs
	}
	return Address{Kind: kind, Value: value}, ""
}

const notAnAddressIs = "an address is `id=…`, `name=…`, `testid=…` or `ref=…`, copied " +
	"from the control's own line in the tree."

const NotAnAddress = "is not an address"

var bareRef = regexp.MustCompile(`^(f\d+)?e\d+$`)

var bareID = regexp.MustCompile(`^[A-Za-z][\w:.-]*$`)

func unquoteAddress(value string) string {
	if len(value) >= 2 && strings.HasPrefix(value, `"`) && strings.HasSuffix(value, `"`) {
		var out string
		if json.Unmarshal([]byte(value), &out) == nil {
			return out
		}
		return value[1 : len(value)-1]
	}
	return value
}

func knownAddress(kind string) bool {
	for _, known := range AddressKinds {
		if kind == known {
			return true
		}
	}
	return false
}
