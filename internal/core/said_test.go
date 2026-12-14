package core

import (
	"context"
	"testing"

	"errata-agent/internal/channel/whatsapp"
	"errata-agent/internal/notify"
	"errata-agent/internal/store"
)

func TestAMessageReadIsARowOfTheSaidLayer(t *testing.T) {
	c := loop(t)
	if _, err := c.Inbound(context.Background(), whatsapp.Name,
		"where is the closest minigolf"); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	held, err := c.Store.Messages("", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(held) == 0 {
		t.Fatal("the message the owner sent is on no row")
	}
	first := held[0]
	if first.Author != store.AuthorOwner {
		t.Errorf("the owner's message says author %q", first.Author)
	}
	if first.Channel != whatsapp.Name {
		t.Errorf("the owner's message says channel %q, want %q", first.Channel, whatsapp.Name)
	}
	if first.Origin != store.OriginLive {
		t.Errorf("a message read as it arrived says origin %q", first.Origin)
	}
	if first.Body != "where is the closest minigolf" {
		t.Errorf("the words on the row are %q", first.Body)
	}

	if first.At == "" {
		t.Errorf("the row lost its stamp: %+v", first)
	}
}

func TestAMessageMidRunCarriesTheSpanItLandedIn(t *testing.T) {
	c := loop(t)
	task, err := c.Store.CreateTask("book the kingfisher", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.InboundFrom(context.Background(), whatsapp.Name,
		"make it Thursday instead", Under{TaskID: task.ID}); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	held, err := c.Store.Messages(task.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(held) == 0 || held[0].Body != "make it Thursday instead" {
		t.Fatalf("the span holds %d messages: %+v", len(held), held)
	}
}

func TestAMessageFromTheOwnersPageSaysWhichDoor(t *testing.T) {
	c := loop(t)
	if _, err := c.InboundFrom(context.Background(), ViaOwnerPage,
		"make it Thursday instead", Under{}); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	held, err := c.Store.Messages("", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(held) == 0 {
		t.Fatal("the message the owner typed is on no row")
	}
	if held[0].Channel != ViaOwnerPage {
		t.Errorf("a message off the owner's page says channel %q", held[0].Channel)
	}
}

func TestAMessageIsSearchableAsSoonAsItIsRead(t *testing.T) {
	c := loop(t)
	if _, err := c.Inbound(context.Background(), whatsapp.Name,
		"book the kingfisher for Thursday"); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	hits, err := c.Store.SearchMessages([]string{"kingfisher"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 {
		t.Fatalf("the word the owner used found %d messages: %+v", len(hits), hits)
	}
}

func TestACaptionlessPictureIsARowOfTheSaidLayer(t *testing.T) {
	c := loop(t)
	if _, err := c.InboundFrom(context.Background(), whatsapp.Name, "", Under{
		Arrived: []Arrival{{Bytes: aPhotograph(t, 64, 48), MIME: "image/jpeg"}},
	}); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	held, err := c.Store.Messages("", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(held) != 1 {
		t.Fatalf("a bare photograph is on %d rows: %+v", len(held), held)
	}
	said := held[0]
	if said.Body != "" || len(said.Pictures) != 1 {
		t.Fatalf("the row is %+v", said)
	}
	if said.Author != store.AuthorOwner || said.Channel != whatsapp.Name ||
		said.Origin != store.OriginLive {
		t.Errorf("the row says author %q channel %q origin %q",
			said.Author, said.Channel, said.Origin)
	}

	if _, err := c.Store.GetArtifact(said.Pictures[0]); err != nil {
		t.Errorf("the row names %q, which is on no artifact (%v)", said.Pictures[0], err)
	}

	on := events(t, c, notify.EventInbound)
	if len(on) != 1 {
		t.Fatalf("inbound events = %d", len(on))
	}
	named, _ := on[0]["pictureArtifacts"].([]any)
	if len(named) != 1 || named[0] != said.Pictures[0] {
		t.Errorf("the event names %v and the row names %v", named, said.Pictures)
	}
}

func TestACaptionedPictureIsOneRowCarryingBoth(t *testing.T) {
	c := loop(t)
	if _, err := c.InboundFrom(context.Background(), whatsapp.Name,
		"is this the right kingfisher", Under{
			Arrived: []Arrival{{Bytes: aPhotograph(t, 64, 48), MIME: "image/jpeg"}},
		}); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	hits, err := c.Store.SearchMessages([]string{"kingfisher"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || len(hits[0].Pictures) != 1 {
		t.Fatalf("the caption found %d messages: %+v", len(hits), hits)
	}
}
