package google

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"errata-agent/internal/store"
)

// CallbackPath is where Google sends the owner back after a consent; the server finishes
// the sign-in there.
const CallbackPath = "/google/callback"

func RedirectURI(base string) string {
	return strings.TrimRight(strings.TrimSpace(base), "/") + CallbackPath
}

// Begin starts a consent for an identity and keeps it pending until Google sends the owner
// back; a newer consent for the same identity replaces it.
func Begin(db *store.Store, oauth OAuthClient, identity Identity, base string,
	scopes []string, taskID, stepID string) (Consent, error) {

	if strings.TrimSpace(base) == "" {
		return Consent{}, errors.New("this server has no public address for Google to " +
			"send the owner back to")
	}
	consent, err := StartConsent(oauth, identity, RedirectURI(base), scopes)
	if err != nil {
		return Consent{}, err
	}
	consent.TaskID, consent.StepID = taskID, stepID
	return consent, SaveConsent(db, consent)
}

// ConsentByState finds the pending consent a callback's state belongs to.
func ConsentByState(db *store.Store, state string) (SavedConsent, bool) {
	state = strings.TrimSpace(state)
	if state == "" {
		return SavedConsent{}, false
	}
	for _, identity := range Identities {
		saved, pending := PendingConsent(db, identity)
		if pending && subtle.ConstantTimeCompare([]byte(saved.State), []byte(state)) == 1 {
			return saved, true
		}
	}
	return SavedConsent{}, false
}

type Endpoints struct {
	HTTP     *http.Client
	TokenURL string
	APIBase  string
}

// Finish trades a callback's code for the credential, stores it and ends the consent.
func Finish(ctx context.Context, db *store.Store, oauth OAuthClient, saved SavedConsent,
	code string, at Endpoints) (Credential, error) {

	consent := ResumeConsent(oauth, saved)
	credential, access, err := Exchange(ctx, at.HTTP, consent, code, at.TokenURL)
	if err != nil {
		return Credential{}, err
	}
	if credential.Account == "" && access != "" {
		credential.Account = UserInfoEmail(ctx, at.HTTP, at.APIBase, access)
	}
	if _, err := Save(db, saved.Identity, credential); err != nil {
		return Credential{}, fmt.Errorf("consented, but the credential could not be stored: %w",
			err)
	}
	return credential, ClearConsent(db, saved.Identity)
}

// Granted names the scope sets a credential holds, as ScopeSets names them.
func Granted(credential Credential) []string {
	out := []string{}
	for _, name := range []string{"calendar", "gmail"} {
		for _, scope := range ScopeSets[name] {
			if credential.Has(scope) {
				out = append(out, name)
				break
			}
		}
	}
	return out
}
