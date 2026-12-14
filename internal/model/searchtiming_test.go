package model

import (
	"testing"
	"time"
)

var streamStart = time.Date(2026, 9, 26, 17, 12, 58, 0, time.UTC)

// tickingStream sets StreamNow to return streamStart plus n seconds on its nth read, counting from zero.
func tickingStream(t *testing.T) {
	t.Helper()
	n := 0
	StreamNow = func() time.Time {
		at := streamStart.Add(time.Duration(n) * time.Second)
		n++
		return at
	}
	t.Cleanup(func() { StreamNow = time.Now })
}

func second(n int) time.Time { return streamStart.Add(time.Duration(n) * time.Second) }

const searchItemTwo = `{"type":"web_search_call","id":"ws_2","status":"completed",` +
	`"action":{"type":"search","query":"conrad suite december"}}`

func TestEachHostedSearchIsTimedFromItsOwnStreamEvents(t *testing.T) {
	tickingStream(t)
	out := searching(t, []string{
		`{"type":"response.created","response":{"id":"resp_1","status":"in_progress"}}`,
		`{"type":"response.output_item.added","item":{"type":"reasoning","id":"rs_1"}}`,
		`{"type":"response.output_item.added","item":` + runningSearchItem + `}`,
		`{"type":"response.web_search_call.searching","item_id":"ws_1"}`,
		`{"type":"response.web_search_call.completed","item_id":"ws_1"}`,
		`{"type":"response.output_item.done","item":` + completedSearchItem + `}`,
		`{"type":"response.web_search_call.in_progress","item_id":"ws_2"}`,
		`{"type":"response.output_item.done","item":` + searchItemTwo + `}`,
		`{"type":"response.output_text.delta","delta":"The suite is £420."}`,
		`{"type":"response.completed","response":{"id":"resp_1","status":"completed",` +
			`"model":"gpt-5.6-luna","usage":{"input_tokens":900,"output_tokens":12}}}`,
	})

	if !out.FirstOutputAt.Equal(second(1)) {
		t.Errorf("first output at %s, want the reasoning item at %s", out.FirstOutputAt, second(1))
	}
	if len(out.Searches) != 2 {
		t.Fatalf("searches = %+v, want two", out.Searches)
	}
	for i, want := range []struct {
		id            string
		started, done time.Time
	}{
		{"ws_1", second(2), second(4)},
		{"ws_2", second(6), second(7)},
	} {
		got := out.Searches[i]
		if got.ID != want.id || !got.StartedAt.Equal(want.started) || !got.DoneAt.Equal(want.done) {
			t.Errorf("search %d = %s started %s done %s, want %s started %s done %s",
				i, got.ID, got.StartedAt, got.DoneAt, want.id, want.started, want.done)
		}
	}
}

func TestASearchOnlyTheFinalResponseNamesIsTimedAtThatResponse(t *testing.T) {
	tickingStream(t)
	out := searching(t, []string{
		`{"type":"response.created","response":{"id":"resp_1","status":"in_progress"}}`,
		`{"type":"response.output_text.delta","delta":"The suite is £420."}`,
		`{"type":"response.completed","response":{"id":"resp_1","status":"completed",` +
			`"model":"gpt-5.6-luna","output":[` + completedSearchItem + `],` +
			`"usage":{"input_tokens":900,"output_tokens":12}}}`,
	})

	if !out.FirstOutputAt.Equal(second(1)) {
		t.Errorf("first output at %s, want the first delta at %s", out.FirstOutputAt, second(1))
	}
	if len(out.Searches) != 1 {
		t.Fatalf("searches = %+v, want one", out.Searches)
	}
	got := out.Searches[0]
	if !got.StartedAt.Equal(second(2)) || !got.DoneAt.Equal(second(2)) {
		t.Errorf("search started %s done %s, want both at the final response %s",
			got.StartedAt, got.DoneAt, second(2))
	}
}
