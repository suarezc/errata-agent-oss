package core

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"errata-agent/internal/store"
)

func (c *Core) Owner() (store.Owner, error) { return c.Store.GetOwner() }

func (c *Core) SetOwner(update store.OwnerUpdate) (store.Owner, error) {
	c.readBack()
	apart := c.Store.Apart()
	owner, err := c.setOwner(apart, update)
	if err == nil {
		c.commitApart(apart, "Owner: the profile edited")
	}
	return owner, err
}

func (c *Core) setOwner(on *store.Store, update store.OwnerUpdate) (store.Owner, error) {
	if err := checkTimezone(update.Timezone); err != nil {
		return store.Owner{}, err
	}
	var owner store.Owner
	if err := on.Tx(func(tx *store.Store) error {
		var changed []string
		var err error
		owner, changed, err = tx.UpdateOwner(update)
		if err != nil || len(changed) == 0 {
			return err
		}
		return tx.Append(EventOwnerUpdated, store.EventIDs{}, map[string]any{
			"fields": changed,
		})
	}); err != nil {
		return store.Owner{}, err
	}
	return owner, nil
}

func (c *Core) SetOwnerField(field, value string) (store.Owner, error) {
	field = strings.TrimSpace(field)
	if !store.IsOwnerField(field) {
		return store.Owner{}, fmt.Errorf("%q is not a field of the profile", field)
	}
	body, err := json.Marshal(map[string]string{field: strings.TrimSpace(value)})
	if err != nil {
		return store.Owner{}, err
	}
	var update store.OwnerUpdate
	if err := json.Unmarshal(body, &update); err != nil {
		return store.Owner{}, err
	}
	return c.setOwner(c.Store, update)
}

const TimezoneHint = "use an IANA name like America/New_York"

func checkTimezone(timezone *string) error {
	if timezone == nil {
		return nil
	}
	zone := strings.TrimSpace(*timezone)
	if zone == "" {
		return nil
	}
	if iana, abbreviation := store.ZoneFor(zone); abbreviation {
		return fmt.Errorf("%q is a fixed offset rather than a place, so it would never "+
			"observe daylight saving: %s — %s for that one", zone, TimezoneHint, iana)
	}
	if _, err := time.LoadLocation(zone); err != nil {
		return fmt.Errorf("%q is not a timezone this machine knows: %s", zone, TimezoneHint)
	}
	return nil
}

func (c *Core) Preferences() ([]store.PreferenceFile, error) {
	return c.Store.PreferenceFiles()
}

func (c *Core) ForgetCredential(id string) (store.Account, error) {
	var removed store.Account
	if err := c.Store.Tx(func(tx *store.Store) error {
		var err error
		removed, err = tx.DeleteAccount(id)
		if err != nil {
			return err
		}
		return tx.Append(EventCredentialDeleted, store.EventIDs{}, map[string]any{
			"integration": removed.Host,
		})
	}); err != nil {
		return store.Account{}, err
	}
	return removed, nil
}
