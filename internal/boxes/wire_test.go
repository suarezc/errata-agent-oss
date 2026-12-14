package boxes

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"errata-agent/internal/execd"
	"errata-agent/internal/store"
)

func TestTheServerAndTheDaemonAgreeOverOneWire(t *testing.T) {
	root := t.TempDir()
	daemon := &execd.Daemon{Token: "e0e0", Root: root}
	handler, err := daemon.Handler()
	if err != nil {
		t.Fatal(err)
	}
	box := httptest.NewServer(handler)
	defer box.Close()

	session, err := Dial(store.Box{VMID: 9300, Address: box.URL}, "e0e0")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	whole := strings.Repeat("a line of the answer\n", 500) + "the fact is here\n"

	if err := session.Put(ctx, "answers/standing_read-412.txt", whole); err != nil {
		t.Fatal(err)
	}
	found, err := session.Run(ctx, "grep -n 'the fact' answers/standing_read-412.txt", 0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(found.Stdout, "501:the fact is here") || found.Exit != 0 {
		t.Fatalf("the grep answered %+v", found)
	}
	sliced, err := session.Run(ctx, "sed -n '501p' answers/standing_read-412.txt", 0)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(sliced.Stdout) != "the fact is here" {
		t.Fatalf("the slice answered %+v", sliced)
	}
}
