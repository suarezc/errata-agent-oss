package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/trips"
)

func tripped(t *testing.T, c *client) trips.Trip {
	t.Helper()
	trip, err := trips.Write(trips.Capture{
		DataDir: c.dir, TaskID: "t1", StepID: "s1", Kind: trips.KindGuard,
		Rule: "repeated_call", Call: &trips.Call{Name: "click", Arguments: `{"name":"Book"}`},
		Reason:   "the worker made the same call 3 times in a row",
		Snapshot: "- Page URL: https://hostelworld.example/checkout",
		Page: trips.Page{
			URL: "https://hostelworld.example/checkout", Title: "Checkout",
			HTML: "<html><body><h1>Checkout</h1></body></html>", Text: "Checkout",
		},
		Screenshot: []byte("\x89PNG\r\n\x1a\nnot really a png"),
		At:         time.Date(2026, 9, 4, 18, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	return trip
}

func TestTheTripsRouteListsWhatWasCaptured(t *testing.T) {
	c := newClient(t)
	written := tripped(t, c)

	var listed []trips.Trip
	c.do(http.MethodGet, "/trips", nil, http.StatusOK, &listed)
	if len(listed) != 1 {
		t.Fatalf("trips = %+v", listed)
	}
	trip := listed[0]
	if trip.ID != written.ID || trip.Kind != trips.KindGuard ||
		trip.URL != "https://hostelworld.example/checkout" || trip.TaskID != "t1" {
		t.Errorf("the listing does not say what tripped where: %+v", trip)
	}
	if trip.At != "2026-09-04T18:00:00Z" {
		t.Errorf("at = %q", trip.At)
	}
}

func TestATripsFileIsServedFromItsBundle(t *testing.T) {
	c := newClient(t)
	trip := tripped(t, c)

	if body := c.raw(http.MethodGet, "/trips/"+trip.ID+"/"+trips.FilePage); !strings.Contains(
		body, "<h1>Checkout</h1>") {
		t.Errorf("page.html = %q", body)
	}
	if body := c.raw(http.MethodGet, "/trips/"+trip.ID+"/"+trips.FileVisible); body != "Checkout" {
		t.Errorf("visible.txt = %q", body)
	}

	rec := record(c.server, newRequest(http.MethodGet, "/trips/"+trip.ID+"/"+trips.FilePage))
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/plain") {
		t.Errorf("content type = %q", got)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("the captured page is served without nosniff")
	}
}

func TestATripsFileTakesTheTokenInTheQuery(t *testing.T) {
	c := newClient(t)
	trip := tripped(t, c)

	rec := record(c.server, authless(http.MethodGet,
		"/trips/"+trip.ID+"/"+trips.FileTrip+"?token="+testToken))
	if rec.Code != http.StatusOK {
		t.Fatalf("with the token in the query = %d: %s", rec.Code, rec.Body.String())
	}
	rec = record(c.server, authless(http.MethodGet, "/trips/"+trip.ID+"/"+trips.FileTrip))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("with no token at all = %d", rec.Code)
	}
}

func TestATripsFileWillNotClimbOutOfItsBundle(t *testing.T) {
	c := newClient(t)
	trip := tripped(t, c)
	if err := os.WriteFile(filepath.Join(c.dir, "secret.txt"), []byte("no"), 0o600); err != nil {
		t.Fatal(err)
	}

	rec := record(c.server, newRequest(http.MethodGet,
		"/trips/"+trip.ID+"/../../secret.txt"))
	if rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), "no") {
		t.Error("a path out of the bundle was served")
	}
}
