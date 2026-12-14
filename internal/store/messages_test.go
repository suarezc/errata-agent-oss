package store

import (
	"reflect"
	"strings"
	"testing"

	"errata-agent/internal/turnlog"
)

func said(t *testing.T, s *Store, path string, turn turnlog.Turn) {
	t.Helper()
	written, err := turnlog.Appended(s.DataDir(), path, turn)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.IndexTurn(path, written); err != nil {
		t.Fatal(err)
	}
}

func TestAMessageIsASpineRowAndAMessageRow(t *testing.T) {
	s := openTestStore(t)
	written, err := s.AddMessage(MessageInput{
		Channel: "whatsapp", Author: AuthorOwner, Body: "where is the closest minigolf",
		TaskID: "t1", Origin: OriginLive,
	})
	if err != nil {
		t.Fatal(err)
	}
	if written.ObservationID == 0 || written.At == "" {
		t.Fatalf("the message came back without an id or a stamp: %+v", written)
	}
	var kind, at string
	if err := s.q.QueryRow("SELECT kind, at FROM observations WHERE id = ?",
		written.ObservationID).Scan(&kind, &at); err != nil {
		t.Fatal(err)
	}
	if kind != ObservationMessage {
		t.Errorf("the spine row says kind %q, want %q", kind, ObservationMessage)
	}
	if at != written.At {
		t.Errorf("the spine says %q and the message says %q", at, written.At)
	}
	held, err := s.Messages("", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(held) != 1 {
		t.Fatalf("the table holds %d messages", len(held))
	}
	if !reflect.DeepEqual(held[0], written) {
		t.Errorf("the row read back is %+v, want %+v", held[0], written)
	}
}

func TestAPictureWithNoCaptionIsAMessage(t *testing.T) {
	s := openTestStore(t)
	written, err := s.AddMessage(MessageInput{
		Channel: "whatsapp", Author: AuthorOwner, Pictures: []string{"a4", "a5"},
		TaskID: "t1", Origin: OriginLive,
	})
	if err != nil {
		t.Fatal(err)
	}
	if written.Body != "" || len(written.Pictures) != 2 {
		t.Fatalf("the row is %+v", written)
	}
	held, err := s.Messages("", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(held) != 1 || !reflect.DeepEqual(held[0].Pictures, []string{"a4", "a5"}) {
		t.Fatalf("the row read back is %+v", held)
	}
	if held[0].Author != AuthorOwner || held[0].Origin != OriginLive {
		t.Errorf("a captionless picture says author %q origin %q",
			held[0].Author, held[0].Origin)
	}

	hits, err := s.SearchMessages([]string{"a4"}, 0)
	if err != nil || len(hits) != 0 {
		t.Errorf("an artifact id found %d messages (%v)", len(hits), err)
	}
}

func TestAPictureWithACaptionIsOneRowCarryingBoth(t *testing.T) {
	s := openTestStore(t)
	if _, err := s.AddMessage(MessageInput{
		Channel: "whatsapp", Author: AuthorOwner, Body: "is this the right kingfisher",
		Pictures: []string{"a4"}, Origin: OriginLive,
	}); err != nil {
		t.Fatal(err)
	}
	hits, err := s.SearchMessages([]string{"kingfisher"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || !reflect.DeepEqual(hits[0].Pictures, []string{"a4"}) {
		t.Fatalf("the caption found %d messages: %+v", len(hits), hits)
	}
}

func TestAMessageWithNeitherWordsNorPicturesIsNotWrittenDown(t *testing.T) {
	s := openTestStore(t)
	if _, err := s.AddMessage(MessageInput{Author: AuthorOwner, Body: "  "}); err == nil {
		t.Fatal("a message with neither words nor pictures was taken")
	}
	if _, err := s.AddMessage(MessageInput{
		Author: AuthorOwner, Body: " ", Pictures: []string{"  "},
	}); err == nil {
		t.Fatal("a message whose only picture is blank was taken")
	}
	var spine int
	if err := s.q.QueryRow("SELECT count(*) FROM observations").Scan(&spine); err != nil {
		t.Fatal(err)
	}
	if spine != 0 {
		t.Errorf("%d spine rows were left behind", spine)
	}
}

func TestAMessageIsFoundByAWordInIt(t *testing.T) {
	s := openTestStore(t)
	for _, one := range []MessageInput{
		{Channel: "whatsapp", Author: AuthorOwner, Body: "book the kingfisher for Thursday"},
		{Channel: "whatsapp", Author: AuthorAgent, Body: "The Kingfisher is held at 7:30."},
		{Channel: "owner-page", Author: AuthorOwner, Body: "what time does the ferry leave"},
	} {
		if _, err := s.AddMessage(one); err != nil {
			t.Fatal(err)
		}
	}
	hits, err := s.SearchMessages([]string{"kingfisher"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 2 {
		t.Fatalf("the word is in two messages and the search found %d: %+v", len(hits), hits)
	}
	for _, hit := range hits {
		if !strings.Contains(strings.ToLower(hit.Body), "kingfisher") {
			t.Errorf("a hit is %q", hit.Body)
		}
	}
	if none, err := s.SearchMessages([]string{"minigolf"}, 0); err != nil || len(none) != 0 {
		t.Errorf("a word nobody said found %d messages (%v)", len(none), err)
	}
}

func TestMessagesNarrowToOneSpan(t *testing.T) {
	s := openTestStore(t)
	for _, one := range []MessageInput{
		{Channel: "whatsapp", Author: AuthorOwner, Body: "book it", TaskID: "t1"},
		{Channel: "whatsapp", Author: AuthorAgent, Body: "Booked.", TaskID: "t1"},
		{Channel: "owner-page", Author: AuthorOwner, Body: "and the other one", TaskID: "t2"},
	} {
		if _, err := s.AddMessage(one); err != nil {
			t.Fatal(err)
		}
	}
	held, err := s.Messages("t1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(held) != 2 {
		t.Fatalf("t1 holds %d messages", len(held))
	}
	if held[0].Author != AuthorOwner || held[1].Author != AuthorAgent {
		t.Errorf("the thread is out of order: %+v", held)
	}
}

func TestTheBackfillReadsTheMessagesOutOfTheTurnLogs(t *testing.T) {
	s := openTestStore(t)
	conversation := turnlog.ChannelPath("whatsapp")
	said(t, s, conversation, turnlog.Turn{
		At: "2026-09-17T14:02:00.000Z", Kind: turnlog.KindItem, Seat: turnlog.SeatAgent,
		ToolOutput: "<message at=\"Thu 17 Sep, 10:02am\">\n" +
			"where is the closest minigolf\n</message>\n",
	})
	said(t, s, conversation, turnlog.Turn{
		At: "2026-09-17T14:06:00.000Z", Kind: turnlog.KindItem, Seat: turnlog.SeatAgent,
		ToolOutput: "<message at=\"Thu 17 Sep, 10:06am\">\nmake it Thursday instead\n" +
			"</message>\n<under task=\"t4\" question=\"\"/>\n",
	})

	said(t, s, conversation, turnlog.Turn{
		At: "2026-09-17T14:07:00.000Z", Kind: turnlog.KindItem, Seat: turnlog.SeatAgent,
		ToolOutput: "<moment at=\"Thu 17 Sep, 10:07am\">\nCheck the ferry\n</moment>\n",
	})

	said(t, s, turnlog.StepPath("t4", "s9"), turnlog.Turn{
		At: "2026-09-17T14:09:00.000Z", Kind: turnlog.KindTool, Seat: turnlog.SeatAgent,
		ToolName: tellTool,
		ToolInput: `{"messages":[{"text":"Putt Putt on Rata Ave is the closest.",` +
			`"kind":null,"attach":null},{"text":"It is open until 9.",` +
			`"kind":null,"attach":null}]}`,
		ToolOutput: "Sent 2 messages. The words are with them now.",
	})

	said(t, s, turnlog.StepPath("t4", "s9"), turnlog.Turn{
		At: "2026-09-17T14:11:00.000Z", Kind: turnlog.KindTool, Seat: turnlog.SeatAgent,
		ToolName:  tellTool,
		ToolInput: `{"messages":[{"text":"` + strings.Repeat("the whole itinerary ", 600) + `"}]}`,
	})

	done, err := s.BackfillMessages()
	if err != nil {
		t.Fatal(err)
	}
	if done.Lines != 5 {
		t.Errorf("the pass looked at %d lines, want 5 (%s)", done.Lines, done)
	}
	if done.Rows != 4 || done.Skipped != 1 {
		t.Errorf("the pass wrote %s, want 4 rows and 1 skipped", done)
	}

	held, err := s.Messages("", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(held) != 4 {
		t.Fatalf("the table holds %d messages: %+v", len(held), held)
	}
	for _, one := range held {
		if one.Origin != OriginBackfill {
			t.Errorf("a backfilled row says origin %q", one.Origin)
		}
		if one.Channel != "" {
			t.Errorf("a backfilled row claims channel %q, which no log says", one.Channel)
		}
		if len(one.Pictures) != 0 {
			t.Errorf("a backfilled row claims pictures %v; a turn log holds the "+
				"words alone", one.Pictures)
		}
	}
	first := held[0]
	if first.Author != AuthorOwner || first.Body != "where is the closest minigolf" {
		t.Errorf("the first message is %+v", first)
	}
	if first.At != "2026-09-17T14:02:00.000Z" || first.TaskID != "" {
		t.Errorf("the first message lost its stamp or its span: %+v", first)
	}
	if held[1].TaskID != "t4" || held[1].Body != "make it Thursday instead" {
		t.Errorf("the message typed under a span is %+v", held[1])
	}
	if held[2].Author != AuthorAgent ||
		held[2].Body != "Putt Putt on Rata Ave is the closest." {
		t.Errorf("the first told message is %+v", held[2])
	}
	if held[3].Author != AuthorAgent || held[3].Body != "It is open until 9." {
		t.Errorf("the second told message is %+v", held[3])
	}

	hits, err := s.SearchMessages([]string{"minigolf"}, 0)
	if err != nil || len(hits) != 1 {
		t.Errorf("the backfilled words found %d messages (%v)", len(hits), err)
	}
}

func TestTheBackfillRunTwiceWritesTheSameTable(t *testing.T) {
	s := openTestStore(t)
	said(t, s, turnlog.ChannelPath("whatsapp"), turnlog.Turn{
		At: "2026-09-17T14:02:00.000Z", Kind: turnlog.KindItem, Seat: turnlog.SeatAgent,
		ToolOutput: "<message at=\"Thu 17 Sep, 10:02am\">\nbook the kingfisher\n</message>\n",
	})
	live, err := s.AddMessage(MessageInput{
		Channel: "whatsapp", Author: AuthorAgent, Body: "Booked for 7:30.",
		Origin: OriginLive,
	})
	if err != nil {
		t.Fatal(err)
	}
	for pass := 1; pass <= 2; pass++ {
		done, err := s.BackfillMessages()
		if err != nil {
			t.Fatal(err)
		}
		if done.Rows != 1 {
			t.Errorf("pass %d wrote %s", pass, done)
		}
		held, err := s.MessageCount()
		if err != nil {
			t.Fatal(err)
		}
		if held != 2 {
			t.Fatalf("after pass %d the table holds %d messages", pass, held)
		}
	}

	held, err := s.Messages("", 0)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(held[0], live) {
		t.Errorf("the live row is now %+v, was %+v", held[0], live)
	}

	hits, err := s.SearchMessages([]string{"kingfisher"}, 0)
	if err != nil || len(hits) != 1 {
		t.Errorf("the search found %d messages after two passes (%v)", len(hits), err)
	}
}

func TestAnOpenBuildsTheSaidLayerOffTheLogs(t *testing.T) {
	dir := t.TempDir()
	if _, err := turnlog.Appended(dir, turnlog.ChannelPath("whatsapp"), turnlog.Turn{
		At: "2026-09-17T14:02:00.000Z", Kind: turnlog.KindItem, Seat: turnlog.SeatAgent,
		ToolOutput: "<message at=\"Thu 17 Sep, 10:02am\">\nbook the kingfisher\n</message>\n",
	}); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	held, err := s.Messages("", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(held) != 1 || held[0].Body != "book the kingfisher" {
		t.Fatalf("the open read %d messages off the log: %+v", len(held), held)
	}
	if held[0].Author != AuthorOwner || held[0].Origin != OriginBackfill {
		t.Errorf("the row the open wrote is %+v", held[0])
	}
	marker, _, err := s.Setting(MessagesBuilt)
	if err != nil || !strings.HasPrefix(marker, MessagesVersion+" ") {
		t.Errorf("the marker is %q (%v)", marker, err)
	}
}
