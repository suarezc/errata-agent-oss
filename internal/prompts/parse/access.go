package parse

import (
	"fmt"

	"errata-agent/internal/store"
)

type AccessClass string

const (
	AccessRead  AccessClass = "read"
	AccessWrite AccessClass = "write"

	AccessSend AccessClass = "send"

	AccessPay        AccessClass = "pay"
	AccessCredential AccessClass = "credential"
)

const AccessWeb = "web"

type Need struct {
	Domain string      `json:"domain"`
	Class  AccessClass `json:"class"`

	Resource string `json:"resource"`

	Reason string `json:"reason,omitempty"`

	Via string `json:"via,omitempty"`
}

func (n Need) Key() string { return n.Domain + " " + string(n.Class) }

func AccessDomain(raw string) string {
	return store.SiteHost(raw)
}

func MergeNeeds(sets ...[]Need) []Need {
	out := []Need{}
	seen := map[string]bool{}
	for _, set := range sets {
		for _, need := range set {
			if seen[need.Key()] {
				continue
			}
			seen[need.Key()] = true
			out = append(out, need)
		}
	}
	return out
}

func (n Need) String() string { return fmt.Sprintf("%s/%s", n.Domain, n.Class) }
