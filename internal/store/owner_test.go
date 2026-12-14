package store

import (
	"testing"
)

func TestTheOwnerProfileRoundTripsAndUpdatesInPart(t *testing.T) {
	s := openTestStore(t)

	empty, err := s.GetOwner()
	if err != nil {
		t.Fatal(err)
	}
	if empty.Set() {
		t.Errorf("an unwritten profile says it is set: %+v", empty)
	}

	owner, changed, err := s.UpdateOwner(OwnerUpdate{
		Name:    ptr("Alex Rivera"),
		Email:   ptr("alex@errata.example"),
		Phone:   ptr("+1 561 555 0134"),
		Address: ptr("742 Evergreen Terrace\nApt 4"),
		City:    ptr("East Peoria"), Region: ptr("IL"), PostalCode: ptr("61611"),
		Country: ptr("US"), Timezone: ptr("America/New_York"), HomeZip: ptr("61611"),
		Notes: ptr("I prefer Cinemark. No seafood."),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(changed) != len(OwnerFields) {
		t.Errorf("changed = %v, want every field", changed)
	}
	if owner.UpdatedAt == "" {
		t.Error("the profile was written with no updated_at")
	}
	read, err := s.GetOwner()
	if err != nil {
		t.Fatal(err)
	}
	if read != owner {
		t.Errorf("read back %+v, wrote %+v", read, owner)
	}

	if read.Address != "742 Evergreen Terrace\nApt 4" {
		t.Errorf("address = %q", read.Address)
	}

	after, changed, err := s.UpdateOwner(OwnerUpdate{Phone: ptr("+1 561 555 0199")})
	if err != nil {
		t.Fatal(err)
	}
	if len(changed) != 1 || changed[0] != "phone" {
		t.Errorf("changed = %v, want the phone alone", changed)
	}
	if after.Phone != "+1 561 555 0199" {
		t.Errorf("phone = %q", after.Phone)
	}
	if after.Name != owner.Name || after.Notes != owner.Notes || after.HomeZip != owner.HomeZip {
		t.Errorf("a one-field update moved something else: %+v", after)
	}

	_, changed, err = s.UpdateOwner(OwnerUpdate{Phone: ptr("+1 561 555 0199")})
	if err != nil {
		t.Fatal(err)
	}
	if len(changed) != 0 {
		t.Errorf("changed = %v, want nothing", changed)
	}
}
