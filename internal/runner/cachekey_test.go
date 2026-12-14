package runner

import (
	"fmt"
	"strings"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
)

func squashed(t *testing.T, w *Window, items []model.Item, memo string) []model.Item {
	t.Helper()
	frozen, over := w.Begin(items)
	if !over {
		t.Fatal("the conversation is under the budget, so there is no head to key on")
	}
	if !w.Finish(memo, frozen) {
		t.Fatal("the memo was refused")
	}
	done, ready := w.Take()
	if !ready {
		t.Fatal("the memo did not come back")
	}
	return Apply(items, done)
}

func exchangeOf(n int, text string) []model.Item {
	call := model.FunctionCall{ID: fmt.Sprintf("e%d", n), Name: "search",
		Arguments: []byte(fmt.Sprintf(`{"query":%q}`, text))}
	return []model.Item{
		model.UserItem(text),
		model.CallItem(call),
		model.OutputItem(call.ID, "what the search answered for "+text),
	}
}

func stateBlock(turn int) model.Item {
	return model.UserItem(fmt.Sprintf("<%s>\nturn %d, and everything that changed with it\n</%s>",
		prompts.LoopStateBlock, turn, prompts.LoopStateBlock))
}

func keyOfTurn(system string, window []model.Item) (string, int) {
	input := model.ModelInput{System: system, Items: window}
	input.CacheBoundary = cacheBoundaryOf(input)
	return model.BuildCodexOAuthRequest(input, "gpt-5.6-luna").PromptCacheKey, input.CacheBoundary
}

func TestEveryCallCarriesACacheBoundaryAtTheHeadOfTheWindow(t *testing.T) {
	w := &Window{Budget: 2000}
	window := squashed(t, w, aThread(20, 1200), "where this conversation stands")
	key, at := keyOfTurn("SYSTEM", append(window, stateBlock(1)))
	if key == "" {
		t.Fatal("no prompt_cache_key for a window with a head")
	}

	if at != len(window[0].Text) {
		t.Errorf("boundary = %d, want %d (the whole head)", at, len(window[0].Text))
	}
	if !IsMemo(window[0]) {
		t.Fatalf("the first item is not the memo: %+v", window[0])
	}

	if strings.Contains(key, memoHead) {
		t.Error("the cache key carries the head verbatim")
	}
}

func TestTheCacheKeyHoldsAcrossConsecutiveTurnsOfOneThread(t *testing.T) {
	w := &Window{Budget: 4000}

	window := squashed(t, w, append(aThread(20, 1200), stateBlock(1)),
		"where this conversation stands")
	want, _ := keyOfTurn("SYSTEM", window)
	if want == "" {
		t.Fatal("no key on the first turn")
	}
	head := window[0].Text

	for turn := 2; turn <= 4; turn++ {
		next := append([]model.Item(nil), window[:len(window)-1]...)
		next = append(next, exchangeOf(turn+90, "a later question entirely")...)
		next = append(next, stateBlock(turn))

		if _, over := w.Begin(next); over {
			t.Fatalf("turn %d: the window squashed again, so the head moved", turn)
		}
		window = next
		if window[0].Text != head {
			t.Fatalf("turn %d: the head was rewritten with nothing squashed", turn)
		}
		got, _ := keyOfTurn("SYSTEM", window)
		if got != want {
			t.Errorf("turn %d: key = %q, want %q — the key rotated on a turn "+
				"where nothing fell", turn, got, want)
		}

		last := window[len(window)-1]
		if !IsStateBlock(last) || !strings.Contains(last.Text, fmt.Sprintf("turn %d,", turn)) {
			t.Fatalf("turn %d: the state block did not change: %q", turn, last.Text)
		}
	}
}

func TestTheCacheKeyIgnoresTheStateBlockAndTheLastItem(t *testing.T) {
	w := &Window{Budget: 2000}
	window := squashed(t, w, aThread(20, 1200), "where this conversation stands")
	one, _ := keyOfTurn("SYSTEM", append(append([]model.Item(nil), window...), stateBlock(1)))
	two, _ := keyOfTurn("SYSTEM", append(append([]model.Item(nil), window...), stateBlock(77)))
	if one != two || one == "" {
		t.Errorf("a rewritten state block moved the key: %q vs %q", one, two)
	}

	longer := append(append([]model.Item(nil), window...),
		model.AssistantItem("and one more thing the agent said"), stateBlock(1))
	three, _ := keyOfTurn("SYSTEM", longer)
	if three != one {
		t.Errorf("a new tail item moved the key: %q vs %q", three, one)
	}
}

func TestTheCacheKeyRotatesWhenTheHeadOrTheSystemPromptChanges(t *testing.T) {
	w := &Window{Budget: 2000}
	window := squashed(t, w, aThread(20, 1200), "where this conversation stands")
	base, _ := keyOfTurn("SYSTEM", append(append([]model.Item(nil), window...), stateBlock(1)))
	if base == "" {
		t.Fatal("no key")
	}

	other, _ := keyOfTurn("SYSTEM.", append(append([]model.Item(nil), window...), stateBlock(1)))
	if other == base {
		t.Error("a changed system prompt left the key alone")
	}

	later := append([]model.Item(nil), window...)
	for n := 0; n < 20; n++ {
		later = append(later, exchangeOf(n+900, strings.Repeat("something else ", 40))...)
	}
	afterMemo := squashed(t, w, later, "a later memo, in the writer's own words")
	memoKey, _ := keyOfTurn("SYSTEM", append(append([]model.Item(nil), afterMemo...), stateBlock(1)))
	if memoKey == base {
		t.Error("the memo took the head but the key did not follow it")
	}
}

func TestACallWithNoUserItemAtTheHeadAsksForNoKey(t *testing.T) {

	call := model.FunctionCall{ID: "c1", Name: "search", Arguments: []byte(`{}`)}
	for name, conv := range map[string][]model.Item{
		"a call":         {model.CallItem(call), model.OutputItem("c1", "answer")},
		"the agent":      {model.AssistantItem("I went first")},
		"an empty item":  {model.UserItem("")},
		"nothing at all": {},
	} {
		input := model.ModelInput{System: "s", Items: conv}
		if at := cacheBoundaryOf(input); at != 0 {
			t.Errorf("%s: boundary = %d, want none", name, at)
		}
	}
}

func TestASingleUserTurnIsAllPrefix(t *testing.T) {

	input := model.ModelInput{System: "s", User: "compose the memo"}
	at := cacheBoundaryOf(input)
	if at != len("compose the memo") {
		t.Fatalf("boundary = %d, want %d", at, len("compose the memo"))
	}
	input.CacheBoundary = at
	body := model.BuildCodexOAuthRequest(input, "gpt-5.6-luna")
	if body.PromptCacheKey == "" {
		t.Error("no key for a one-shot call")
	}

	if parts := body.Input[0].Content; len(parts) != 1 || parts[0].Text != "compose the memo" {
		t.Errorf("content = %+v, want the one whole part", parts)
	}
}
