package runner

import (
	"fmt"
	"strings"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
)

func aThread(turns, chars int) []model.Item {
	items := []model.Item{model.UserItem("Book the room.")}
	for i := 0; i < turns; i++ {
		call := model.FunctionCall{ID: fmt.Sprintf("c%d", i), Name: "browser_act",
			Arguments: []byte(fmt.Sprintf(`{"step":%d}`, i))}
		items = append(items, model.CallItem(call),
			model.OutputItem(call.ID, strings.Repeat("x", chars)))
	}
	return items
}

func TestAWindowUnderTheBudgetFreezesNothing(t *testing.T) {
	w := &Window{Budget: 100000}
	if _, ok := w.Begin(aThread(5, 1200)); ok {
		t.Fatal("a window under its budget started a squash")
	}
}

func TestAWindowOverTheBudgetFreezesTheOldestStretch(t *testing.T) {
	w := &Window{Budget: 2000}
	items := aThread(30, 1200)
	frozen, ok := w.Begin(items)
	if !ok {
		t.Fatal("a window at " + fmt.Sprint(WindowTokens(items)) + " tokens froze nothing")
	}
	if frozen.Cutoff <= 0 || frozen.Cutoff >= len(items) {
		t.Fatalf("the cutoff = %d of %d items", frozen.Cutoff, len(items))
	}
	if len(frozen.Items) != frozen.Cutoff {
		t.Errorf("the frozen stretch = %d items for a cutoff of %d",
			len(frozen.Items), frozen.Cutoff)
	}

	kept := WindowTokens(items[frozen.Cutoff:])
	exchange := WindowTokens(items[len(items)-2:])
	if kept > w.tail()+exchange {
		t.Errorf("what stays = %d tokens, past the %d-token tail by more than "+
			"the %d of one exchange", kept, w.tail(), exchange)
	}

	frozen.Items[0] = model.UserItem("rewritten")
	if items[0].Text == "rewritten" {
		t.Error("freezing the stretch rewrote the conversation")
	}
}

func TestACutoffNeverSeparatesACallFromItsAnswer(t *testing.T) {
	w := &Window{Budget: 1200}
	for turns := 8; turns < 40; turns++ {
		items := aThread(turns, 900)
		frozen, ok := w.Begin(items)
		if !ok {
			continue
		}
		w.Abandon()
		at := frozen.Cutoff
		if items[at].CallOutput != nil {
			t.Fatalf("%d turns: the cut left an answer with no call at %d", turns, at)
		}
		if items[at-1].Call != nil {
			t.Fatalf("%d turns: the cut left a call with no answer at %d", turns, at-1)
		}
	}
}

func TestOneSquashRunsAtATimePerConversation(t *testing.T) {
	w := &Window{Budget: 2000}
	items := aThread(30, 1200)
	frozen, ok := w.Begin(items)
	if !ok {
		t.Fatal("nothing froze")
	}
	if _, second := w.Begin(items); second {
		t.Error("a second squash started while the first was out at the writer")
	}

	w.Abandon()
	if _, again := w.Begin(items); !again {
		t.Error("an abandoned squash did not give the claim back")
	}
	w.Abandon()
	if !w.Finish("where this stands", frozen) {
		t.Fatal("the memo was refused")
	}
	if _, third := w.Begin(items); !third {
		t.Error("a finished squash did not give the claim back")
	}
}

func TestTheMemoGoesWhereTheStretchWasAndTheRestIsUntouched(t *testing.T) {
	w := &Window{Budget: 2000}
	items := aThread(30, 1200)
	frozen, ok := w.Begin(items)
	if !ok {
		t.Fatal("nothing froze")
	}

	arrived := model.UserItem("And one more thing.")
	items = append(items, arrived)
	if !w.Finish("Where this stands: the room is not booked.", frozen) {
		t.Fatal("the memo was refused")
	}
	done, ok := w.Take()
	if !ok {
		t.Fatal("the memo did not come back")
	}
	out := Apply(items, done)
	if !IsMemo(out[0]) {
		t.Fatalf("the window does not open on the memo: %+v", out[0])
	}
	if !strings.Contains(out[0].Text, "the room is not booked") {
		t.Errorf("the memo = %q", out[0].Text)
	}
	if got := out[len(out)-1]; got.Text != arrived.Text {
		t.Errorf("what arrived while the writer composed = %+v", got)
	}
	if len(out) != len(items)-frozen.Cutoff+1 {
		t.Errorf("the window = %d items, wanted %d",
			len(out), len(items)-frozen.Cutoff+1)
	}

	if _, again := w.Take(); again {
		t.Error("the memo came back a second time")
	}
	if WindowTokens(out) > w.Budget {
		t.Errorf("the window after the squash = %d tokens, over the %d budget",
			WindowTokens(out), w.Budget)
	}
}

func TestAMemoWrittenAgainstAnOlderGenerationIsRefused(t *testing.T) {
	w := &Window{Budget: 2000}
	items := aThread(30, 1200)
	first, _ := w.Begin(items)
	if !w.Finish("the first memo", first) {
		t.Fatal("the first memo was refused")
	}
	if w.Finish("the same stretch again", first) {
		t.Error("a memo against a generation the window has moved past was put on")
	}
}

func TestAnEmptyMemoIsRefused(t *testing.T) {
	w := &Window{Budget: 2000}
	frozen, _ := w.Begin(aThread(30, 1200))
	if w.Finish("   \n ", frozen) {
		t.Error("an empty memo was put on the window")
	}
	if _, ok := w.Take(); ok {
		t.Error("an empty memo came back")
	}
}

func TestAWorkerThreadWithOneOwnerItemStillSquashes(t *testing.T) {
	w := &Window{Budget: 2000}
	items := aThread(40, 1500)
	frozen, ok := w.Begin(items)
	if !ok {
		t.Fatal("a worker's thread froze nothing")
	}
	if frozen.Cutoff <= 1 {
		t.Errorf("the cutoff = %d: the brief alone is not a stretch", frozen.Cutoff)
	}
}

func TestAnAnswerBiggerThanTheBudgetIsKeptAndTheRestIsCut(t *testing.T) {
	w := &Window{Budget: 2000}
	items := append(aThread(20, 1200), model.UserItem("read it"))
	call := model.FunctionCall{ID: "big", Name: "read", Arguments: []byte(`{}`)}
	items = append(items, model.CallItem(call),
		model.OutputItem(call.ID, strings.Repeat("y", 40000)))
	frozen, ok := w.Begin(items)
	if !ok {
		t.Fatal("nothing froze")
	}
	if frozen.Cutoff > len(items)-2 {
		t.Errorf("the cutoff = %d of %d: the newest answer was frozen",
			frozen.Cutoff, len(items))
	}
	if !w.Finish("the memo", frozen) {
		t.Fatal("the memo was refused")
	}
	done, _ := w.Take()
	out := Apply(items, done)
	if last := out[len(out)-1]; last.CallOutput == nil ||
		len(last.CallOutput.Output) != 40000 {
		t.Error("the answer over the budget was not carried whole")
	}
}

func TestTheStateBlockIsAnItemLikeAnyOther(t *testing.T) {
	state := model.UserItem("<" + prompts.LoopStateBlock + ">\nthe work\n</" +
		prompts.LoopStateBlock + ">")
	if !IsStateBlock(state) {
		t.Fatal("the state block does not read as one")
	}
	if IsStateBlock(model.UserItem("<statement>no</statement>")) {
		t.Error("a word that begins the same read as the state block")
	}
}

func TestNoContentCanStopAWindowOverTheBudgetFromCutting(t *testing.T) {
	const truncated = "<snapshot cut=\"yes\">\n- button \"Continue\" [ref=e2]\n"
	fat := strings.Repeat("z", 9000)
	call := func(n int) model.FunctionCall {
		return model.FunctionCall{ID: fmt.Sprintf("a%d", n), Name: "search_transcripts",
			Arguments: []byte(`{"query":"the checkout page"}`)}
	}

	for name, items := range map[string][]model.Item{

		"every answer quotes a truncated page": func() []model.Item {
			out := []model.Item{model.UserItem("what did the page say?")}
			for i := 0; i < 20; i++ {
				out = append(out, model.CallItem(call(i)),
					model.OutputItem(call(i).ID, truncated+fat))
			}
			return out
		}(),

		"no owner item after the brief": func() []model.Item {
			out := []model.Item{model.UserItem("sign in and take the reading")}
			for i := 0; i < 20; i++ {
				out = append(out, model.CallItem(call(i)),
					model.OutputItem(call(i).ID, fat))
			}
			return out
		}(),

		"no owner item at all": func() []model.Item {
			out := []model.Item{}
			for i := 0; i < 20; i++ {
				out = append(out, model.CallItem(call(i)),
					model.OutputItem(call(i).ID, fat))
			}
			return out
		}(),

		"reasoning in front of every call": func() []model.Item {
			out := []model.Item{model.UserItem("keep going")}
			for i := 0; i < 20; i++ {
				out = append(out,
					model.Item{Opaque: []byte(`{"type":"reasoning"}`)},
					model.CallItem(call(i)), model.OutputItem(call(i).ID, fat))
			}
			return out
		}(),

		"a memo already stands at the head": func() []model.Item {
			out := []model.Item{MemoItem("where this conversation stands")}
			for i := 0; i < 20; i++ {
				out = append(out, model.CallItem(call(i)),
					model.OutputItem(call(i).ID, fat))
			}
			return out
		}(),

		"one item larger than the budget": func() []model.Item {
			out := []model.Item{model.UserItem("read the whole document")}
			for i := 0; i < 6; i++ {
				out = append(out, model.CallItem(call(i)),
					model.OutputItem(call(i).ID, fat))
			}
			return append(out, model.CallItem(call(99)),
				model.OutputItem(call(99).ID, strings.Repeat("y", 200000)))
		}(),

		"nothing but the agent's own words": func() []model.Item {
			out := []model.Item{}
			for i := 0; i < 30; i++ {
				out = append(out, model.AssistantItem(fat))
			}
			return out
		}(),
	} {
		w := &Window{Budget: 2000}
		if over := WindowTokens(items); over <= w.Budget {
			t.Fatalf("%s: the fixture is %d tokens, under the budget", name, over)
		}
		frozen, ok := w.Begin(items)
		if !ok {
			t.Errorf("%s: a window over its budget cut nothing", name)
			continue
		}
		if frozen.Cutoff <= 0 || frozen.Cutoff >= len(items) {
			t.Errorf("%s: the cutoff = %d of %d items", name, frozen.Cutoff, len(items))
			continue
		}
		if !seam(items, frozen.Cutoff) {
			t.Errorf("%s: the cut at %d is not a seam", name, frozen.Cutoff)
		}

		if got := WindowTokens(frozen.Items); got == 0 {
			t.Errorf("%s: the cut froze nothing", name)
		}
	}
}

func TestASingleItemOverTheBudgetIsCarriedWhole(t *testing.T) {
	w := &Window{Budget: 2000}
	one := []model.Item{model.UserItem(strings.Repeat("q", 100000))}
	if _, ok := w.Begin(one); ok {
		t.Error("a conversation of one item was cut, and there is nowhere to cut it")
	}
	two := append(one, model.UserItem("and one more thing"))
	if _, ok := w.Begin(two); !ok {
		t.Error("a second item made no seam to cut on")
	}
}
