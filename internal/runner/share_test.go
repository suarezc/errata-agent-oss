package runner

import (
	"context"

	"strings"
	"testing"
	"time"

	"errata-agent/internal/model"
	"errata-agent/internal/owner"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

func TestShareArtifactIsPrivateUnlessAskedAndPublicExpires(t *testing.T) {
	a := accountsUnder(t)
	map8, err := a.store.AddArtifact(store.ArtifactInput{
		TaskID: a.task.ID, Kind: store.KindDraft, Title: "Eight apartments", Body: "210 Alder St",
	})
	if err != nil {
		t.Fatal(err)
	}
	private, _ := a.tools.owners(context.Background()).shareArtifact(model.FunctionCall{
		Name: schema.ShareArtifactTool, Arguments: []byte(`{"artifactId":"` + map8.ID + `","public":false}`),
	})
	public, _ := a.tools.owners(context.Background()).shareArtifact(model.FunctionCall{
		Name: schema.ShareArtifactTool, Arguments: []byte(`{"artifactId":"` + map8.ID + `","public":true}`),
	})
	shares, err := a.store.ListShares()
	if err != nil || len(shares) != 2 {
		t.Fatalf("shares = %+v (%v)", shares, err)
	}
	byScope := map[string]store.Share{}
	for _, share := range shares {
		byScope[share.Scope] = share
	}

	mine := byScope[store.ShareOwner]
	if mine.ID == "" || mine.ExpiresAt != nil {
		t.Fatalf("public false made %+v, want the owner's share with no expiry", shares)
	}
	if !strings.Contains(private.Output, `"scope":"private"`) ||
		strings.Contains(private.Output, "expiresAt") ||
		!strings.Contains(private.Output, owner.ShareURL(a.store, mine.Key)) {
		t.Errorf("public false answered %s", private.Output)
	}
	if strings.Contains(private.Output, `"owner"`) {
		t.Errorf("the answer names the scope by our word: %s", private.Output)
	}

	theirs := byScope[store.SharePublic]
	if theirs.ID == "" || theirs.ExpiresAt == nil {
		t.Fatalf("public true made %+v, want a public share that expires", shares)
	}
	if until, err := time.Parse(time.RFC3339, *theirs.ExpiresAt); err != nil ||
		time.Until(until) > owner.PublicWindow || time.Until(until) < owner.PublicWindow-time.Hour {
		t.Errorf("the public share lasts until %s", *theirs.ExpiresAt)
	}
	if !strings.Contains(public.Output, `"scope":"public"`) ||
		!strings.Contains(public.Output, `"expiresAt":"`+*theirs.ExpiresAt+`"`) ||
		!strings.Contains(public.Output, owner.ShareURL(a.store, theirs.Key)) {
		t.Errorf("public true answered %s", public.Output)
	}
}

func TestShareArtifactAnswersWithAnAddress(t *testing.T) {
	a := accountsUnder(t)
	map8, err := a.store.AddArtifact(store.ArtifactInput{
		TaskID: a.task.ID, Kind: store.KindDraft, Title: "Eight apartments",
		Body: "210 Alder St, 44 Maple St, …",
	})
	if err != nil {
		t.Fatal(err)
	}

	out, handled := a.tools.owners(context.Background()).shareArtifact(model.FunctionCall{
		Name: schema.ShareArtifactTool, Arguments: []byte(`{"artifactId": "` + map8.ID + `"}`),
	})
	if !handled {
		t.Fatal("share_artifact was not answered")
	}
	shares, err := a.store.ListShares()
	if err != nil || len(shares) != 1 {
		t.Fatalf("shares = %+v (%v)", shares, err)
	}
	address := owner.ShareURL(a.store, shares[0].Key)
	if !strings.Contains(out.Output, address) {
		t.Errorf("share_artifact answered %q, want the address %q", out.Output, address)
	}
	if shares[0].ArtifactID != map8.ID {
		t.Errorf("the share is of %s", shares[0].ArtifactID)
	}
	if shares[0].Scope != store.ShareOwner {
		t.Errorf("share_artifact with public left out made %+v, want the owner's share", shares[0])
	}

	events, err := a.store.EventsForTask(a.task.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, event := range events {
		payload := string(event.Payload)
		if strings.Contains(payload, shares[0].Key) {
			t.Fatalf("the %s event carries the key: %s", event.Type, payload)
		}
		if event.Type == EventArtifactShared && strings.Contains(payload, map8.ID) {
			found = true
		}
	}
	if !found {
		t.Error("nothing on the record says the artifact was shared")
	}

	empty, _ := a.tools.owners(context.Background()).shareArtifact(model.FunctionCall{
		Name: schema.ShareArtifactTool, Arguments: []byte(`{"artifactId": ""}`)})
	if !strings.Contains(empty.Output, schema.ReasonNothingGiven) {
		t.Errorf("an empty share = %q", empty.Output)
	}
	missing, _ := a.tools.owners(context.Background()).shareArtifact(model.FunctionCall{
		Name: schema.ShareArtifactTool, Arguments: []byte(`{"artifactId": "aNope"}`)})
	if !strings.Contains(missing.Output, schema.ReasonStoreError) {
		t.Errorf("sharing something that is not there = %q", missing.Output)
	}

	if _, handled := a.tools.owners(context.Background()).shareArtifact(model.FunctionCall{Name: "look"}); handled {
		t.Error("share_artifact answered a look")
	}
}
