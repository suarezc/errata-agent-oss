package browser

import (
	"encoding/json"
	"strings"
)

const AddressMarker = `/* errata: addresses */`

func IsAddressProbe(code string) bool { return strings.Contains(code, AddressMarker) }

const GuardMarker = `/* errata: guard `

func GuardWords(code string) (string, bool) {
	_, rest, found := strings.Cut(code, GuardMarker)
	if !found {
		return "", false
	}
	end := strings.Index(rest, " */")
	if end < 0 {
		return "", false
	}
	var out string
	if json.Unmarshal([]byte(strings.TrimSpace(rest[:end])), &out) != nil {
		return "", false
	}
	return out, true
}
