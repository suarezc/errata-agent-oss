package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/store"
)

func searchCall(id string, resultChars int) model.Item {
	raw, _ := json.Marshal(map[string]any{
		"id": id, "type": "web_search_call", "status": "completed",
		"action": map[string]any{"type": "search", "query": "hostels near the old town"},
		"results": []map[string]any{{"url": "https://example.com/" + id,
			"snippet": strings.Repeat("r", resultChars)}},
	})
	return model.Item{Opaque: raw}
}

func reasoning(chars int) model.Item {
	raw, _ := json.Marshal(map[string]any{"type": "reasoning",
		"encrypted_content": strings.Repeat("e", chars)})
	return model.Item{Opaque: raw}
}

func TestTheBilledCountMeasuresTheWindowWhenOneExists(t *testing.T) {
	w := &Window{Budget: 10000}
	items := aThread(4, 1200)
	if _, ok := w.Begin(items); ok {
		t.Fatal("a window whose estimate is under the budget froze before any count")
	}
	w.Billed(&model.Usage{InputTokens: 9000}, items)
	if size, billed := w.measure(items); size != 9000 || billed != 9000 {
		t.Fatalf("measure = %d from %d, want the billed 9000", size, billed)
	}
	added := append(items, model.UserItem(strings.Repeat("y", 8000)))
	if size, _ := w.measure(added); size != 9000+estTokens(8000) {
		t.Fatalf("measure = %d, want 9000 plus the %d-token estimate of the added item",
			size, estTokens(8000))
	}
	if _, ok := w.Begin(added); !ok {
		t.Fatal("billed 9000 plus 2000 added froze nothing against a budget of 10000")
	}
}

func TestAWindowBilledPastTheBudgetSquashes(t *testing.T) {
	w := &Window{Budget: DefaultWindowTokens}
	items := aThread(30, 1200)
	if WindowTokens(items) >= DefaultWindowTokens {
		t.Fatal("the fixture's estimate is already past the budget")
	}
	w.Billed(&model.Usage{InputTokens: DefaultWindowTokens + 1}, items)
	frozen, ok := w.Begin(items)
	if !ok {
		t.Fatal("a window billed past the budget froze nothing")
	}
	if frozen.Billed != DefaultWindowTokens+1 || frozen.Before != DefaultWindowTokens+1 {
		t.Errorf("frozen before = %d from billed %d", frozen.Before, frozen.Billed)
	}
}

func TestARequestWithNoCountKeepsTheLastOne(t *testing.T) {
	w := &Window{Budget: 10000}
	items := aThread(4, 1200)
	w.Billed(&model.Usage{InputTokens: 7000}, items)
	w.Billed(nil, items)
	w.Billed(&model.Usage{}, items)
	if _, billed := w.measure(items); billed != 7000 {
		t.Fatalf("billed = %d after requests with no count, want 7000", billed)
	}
}

func TestTakingASquashDropsTheBilledCount(t *testing.T) {
	w := &Window{Budget: 2000}
	items := aThread(30, 1200)
	w.Billed(&model.Usage{InputTokens: 50000}, items)
	frozen, ok := w.Begin(items)
	if !ok || !w.Finish("what happened", frozen) {
		t.Fatal("the squash did not finish")
	}
	done, _ := w.Take()
	after := Apply(items, done)
	if size, billed := w.measure(after); billed != 0 || size != WindowTokens(after) {
		t.Fatalf("measure = %d from billed %d after the squash, want the estimate %d",
			size, billed, WindowTokens(after))
	}
}

func TestWithNoCountACarriedSearchIsEstimatedByItsAction(t *testing.T) {
	search := searchCall("ws_1", 40000)
	var carried struct {
		Action json.RawMessage `json:"action"`
	}
	_ = json.Unmarshal(search.Opaque, &carried)
	if got := itemChars(search); got != len(carried.Action) {
		t.Errorf("a %d-byte web_search_call counts %d chars, want its action's %d",
			len(search.Opaque), got, len(carried.Action))
	}
	thought := reasoning(4000)
	if got := itemChars(thought); got != len(thought.Opaque) {
		t.Errorf("a reasoning item counts %d chars, want its %d bytes", got, len(thought.Opaque))
	}

	w := &Window{Budget: 5000}
	items := []model.Item{model.UserItem("Find a hostel.")}
	for i := 0; i < 10; i++ {
		items = append(items, searchCall(fmt.Sprintf("ws_%d", i), 40000))
	}
	if _, ok := w.Begin(items); ok {
		t.Fatalf("ten carried searches with 400 KB of results froze a 5000-token window "+
			"at an estimate of %d", WindowTokens(items))
	}
}

// A window whose estimate was 101,881 tokens while the request billed 19,368.
func TestTheDemoSquashTwoShapeDoesNotSquash(t *testing.T) {
	items := []model.Item{model.UserItem(strings.Repeat("u", 2000))}
	for i := 0; i < 11; i++ {
		call := model.FunctionCall{ID: fmt.Sprintf("c%d", i), Name: "tell",
			Arguments: []byte(`{"messages":[{"text":"` + strings.Repeat("t", 600) + `"}]}`)}
		items = append(items, reasoning(2500), searchCall(fmt.Sprintf("ws_%d", i), 30000),
			reasoning(2500), model.CallItem(call), model.OutputItem(call.ID, `{"sent":true}`),
			model.UserItem(strings.Repeat("u", 900)))
	}
	old := 0
	for _, item := range items {
		if len(item.Opaque) > 0 {
			old += len(item.Opaque)
			continue
		}
		old += itemChars(item)
	}
	if estTokens(old) <= DefaultWindowTokens {
		t.Fatalf("the fixture's old estimate = %d, want past the budget as in the record",
			estTokens(old))
	}

	w := &Window{}
	if _, ok := w.Begin(items); ok {
		t.Fatalf("the action-only estimate %d froze the window", WindowTokens(items))
	}
	w.Billed(&model.Usage{InputTokens: 19368}, items[:len(items)-1])
	if frozen, ok := w.Begin(items); ok {
		t.Fatalf("a window billed at 19,368 froze at %d", frozen.Before)
	}
}

func TestAConversationHandsEachCountAndTheItemsItSent(t *testing.T) {
	t.Setenv(model.EnvProvider, model.ProviderMock)
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	models := model.NewRegistry(nil)
	models.MockRules = []model.MockRule{{Reply: "they close at six."}}

	type billing struct{ input, sent int }
	var got []billing
	conv := &Conversation{
		Caller: &Caller{Store: db, Models: models}, Seat: model.SeatAgent,
		Items:  []model.Item{model.UserItem("when do they close?")},
		Before: func(ctx context.Context, turn int) Done { return Done(turn > 0) },
		OnText: func(ctx context.Context, out model.ModelOutput) Done { return Go },
		Billed: func(usage *model.Usage, sent []model.Item) {
			got = append(got, billing{usage.InputTokens, len(sent)})
		},
	}
	conv.Run(t.Context())
	if len(got) != 1 || got[0].input <= 0 || got[0].sent != 1 {
		t.Fatalf("billed = %+v, want one count for the one item sent", got)
	}
	if len(conv.Items) != 2 {
		t.Fatalf("items = %d after the reply, want 2", len(conv.Items))
	}
}
