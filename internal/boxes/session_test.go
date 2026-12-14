package boxes

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/execd"
	"errata-agent/internal/store"
)

type fakeBox struct {
	server *httptest.Server
	token  string
	files  map[string]string
	ran    []execd.Request
}

func newFakeBox(t *testing.T, token string) *fakeBox {
	t.Helper()
	box := &fakeBox{token: token, files: map[string]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+execd.ExecPath, func(w http.ResponseWriter, r *http.Request) {
		if !box.authorised(r) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var in execd.Request
		_ = json.NewDecoder(r.Body).Decode(&in)
		box.ran = append(box.ran, in)
		_ = json.NewEncoder(w).Encode(execd.Answer{
			Stdout: "ran: " + in.Command, Exit: 0})
	})
	mux.HandleFunc("GET "+execd.HealthPath, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})
	mux.HandleFunc("POST "+execd.PutPath, func(w http.ResponseWriter, r *http.Request) {
		if !box.authorised(r) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var in execd.PutRequest
		_ = json.NewDecoder(r.Body).Decode(&in)
		box.files[in.Path] = in.Content
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})
	box.server = httptest.NewServer(mux)
	t.Cleanup(box.server.Close)
	return box
}

func (b *fakeBox) authorised(r *http.Request) bool {
	return r.Header.Get("Authorization") == "Bearer "+b.token
}

func (b *fakeBox) row(vmid int) store.Box {
	return store.Box{VMID: vmid, Address: b.server.URL}
}

func TestASessionRunsACommandOnTheBoxItWasDialledAt(t *testing.T) {
	box := newFakeBox(t, "e0e0")
	session, err := Dial(box.row(9300), "e0e0")
	if err != nil {
		t.Fatal(err)
	}
	result, err := session.Run(context.Background(), "grep -n owner /work/brief.txt", 30_000)
	if err != nil {
		t.Fatal(err)
	}
	if result.Stdout != "ran: grep -n owner /work/brief.txt" || result.Exit != 0 {
		t.Errorf("result = %+v", result)
	}
	if len(box.ran) != 1 || box.ran[0].TimeoutMS != 30_000 {
		t.Errorf("the box was asked %+v", box.ran)
	}
}

func TestASessionPutsAFileOnTheBox(t *testing.T) {
	box := newFakeBox(t, "e0e0")
	session, err := Dial(box.row(9300), "e0e0")
	if err != nil {
		t.Fatal(err)
	}
	if err := session.Put(context.Background(), "/work/answers/fetch-12.txt", "the whole answer"); err != nil {
		t.Fatal(err)
	}
	if box.files["/work/answers/fetch-12.txt"] != "the whole answer" {
		t.Errorf("the box holds %v", box.files)
	}
}

func TestABoxRefusesACallWithoutItsOwnToken(t *testing.T) {
	box := newFakeBox(t, "e0e0")
	session, err := Dial(box.row(9300), "somebody-elses")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := session.Run(context.Background(), "whoami", 0); err == nil {
		t.Fatal("the box took a call with the wrong token")
	}
}

func TestARowWithNoAddressOrNoTokenIsNoSession(t *testing.T) {
	for what, row := range map[string]struct {
		row   store.Box
		token string
	}{
		"a box that never announced itself": {store.Box{VMID: 9300}, "e0e0"},
		"a box with no token":               {store.Box{VMID: 9300, Address: "192.168.1.60"}, ""},
	} {
		if _, err := Dial(row.row, row.token); err == nil {
			t.Errorf("%s was dialled", what)
		}
	}
}

func TestABareAddressIsDialledOnTheExecPort(t *testing.T) {
	session, err := Dial(store.Box{VMID: 9300, Address: "192.168.1.60"}, "e0e0")
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("http://192.168.1.60:%d", execd.DefaultPort)
	if got := session.(*dialed).base; got != want {
		t.Errorf("the box is dialled at %q, want %q", got, want)
	}
}

func TestAChannelKeepsTheBoxItLeased(t *testing.T) {
	_, db, pool := newTestPool(t)
	ctx := context.Background()
	if err := pool.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	warm(t, db, 2)

	first, err := pool.Channel(ctx, "channel/main.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	again, err := pool.Channel(ctx, "channel/main.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if first.VMID != again.VMID {
		t.Fatalf("the conversation was handed box %d and then box %d", first.VMID, again.VMID)
	}

	other, err := pool.Channel(ctx, "channel/other.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if other.VMID == first.VMID {
		t.Fatal("two conversations were handed the same box")
	}
}

func TestAChannelWhoseBoxDiedIsLeasedAnother(t *testing.T) {
	_, db, pool := newTestPool(t)
	ctx := context.Background()
	if err := pool.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	warm(t, db, 2)

	first, err := pool.Channel(ctx, "channel/main.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.BuryBox(first.VMID, "the host no longer has it"); err != nil {
		t.Fatal(err)
	}
	again, err := pool.Channel(ctx, "channel/main.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if again.VMID == first.VMID {
		t.Fatal("a buried box was handed back")
	}
	if again.Channel != "channel/main.jsonl" {
		t.Errorf("the new lease is to %q", again.Channel)
	}
}

func TestAShellWithNoConversationIsRefused(t *testing.T) {
	_, _, pool := newTestPool(t)
	if _, err := pool.Channel(context.Background(), " "); err == nil {
		t.Fatal("a box was leased to nobody")
	}
}

func TestThePoolsSessionCarriesTheBoxsOwnToken(t *testing.T) {
	_, db, pool := newTestPool(t)
	ctx := context.Background()
	box := newFakeBox(t, "the-minted-token")
	pool.ExecToken = func() (string, error) { return "the-minted-token", nil }
	pool.Dial = func(row store.Box, token string) (Session, error) {
		if token != "the-minted-token" {
			t.Errorf("the pool dialled with token %q", token)
		}
		return Dial(box.row(row.VMID), token)
	}
	if err := pool.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	warm(t, db, 2)

	session, _, err := pool.Session(ctx, "channel/main.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	result, err := session.Run(ctx, "echo hello", 0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Stdout, "echo hello") {
		t.Errorf("result = %+v", result)
	}
}

func TestTheWireOutlivesTheLongestCommand(t *testing.T) {
	if dialTimeout <= time.Duration(execd.MaxTimeoutMS)*time.Millisecond {
		t.Fatalf("the wire gives up after %s, inside the %d ms a command may take",
			dialTimeout, execd.MaxTimeoutMS)
	}
}
