package core

import (
	"strings"
	"testing"
)

func TestTheDeskSetsTheProfileFieldsTheWriterChanged(t *testing.T) {
	c := consolidating(t, "A day.", "Open")
	d := atDesk(t, c)
	profile, err := c.putProfile(d)
	if err != nil {
		t.Fatal(err)
	}
	if got := ran(t, d, "cat /desk/"+ProfileFile); !strings.Contains(got, "name: Alex Rivera\n") {
		t.Fatalf("the profile reads %q, want the owner's name", got)
	}

	ran(t, d, `sed -i 's/^phone:.*/phone: +1 561 555 0134/; s/^city:.*/city: Chicago/' /desk/`+ProfileFile+
		` && echo 'shoe: 10' >> /desk/`+ProfileFile)
	landed := &Landed{}
	c.landProfile(landed, d, profile, false)

	owner, err := c.Store.GetOwner()
	if err != nil {
		t.Fatal(err)
	}
	if owner.Phone != "+1 561 555 0134" || owner.City != "Chicago" || owner.Name != "Alex Rivera" {
		t.Errorf("the owner is %+v, want the phone and city set and the name kept", owner)
	}
	if strings.Join(landed.Profile, ",") != "phone,city" {
		t.Errorf("profile fields = %v, want phone and city", landed.Profile)
	}
	if len(landed.Skipped) != 1 || landed.Skipped[0].Path != ProfileFile {
		t.Errorf("skipped %v, want the line that names no field", landed.Skipped)
	}
}

func TestAReplayLeavesTheProfileAsItIs(t *testing.T) {
	c := consolidating(t, "A day.", "Open")
	d := atDesk(t, c)
	profile, err := c.putProfile(d)
	if err != nil {
		t.Fatal(err)
	}
	ran(t, d, `sed -i 's/^city:.*/city: Chicago/' /desk/`+ProfileFile)
	c.landProfile(&Landed{}, d, profile, true)
	if owner, _ := c.Store.GetOwner(); owner.City == "Chicago" {
		t.Error("a replay set the city")
	}
}
