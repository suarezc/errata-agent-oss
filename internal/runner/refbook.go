package runner

import (
	"context"
	"encoding/json"
	"strings"
	"sync"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
)

// refBook reads a ref from an earlier snapshot as the ref the same line has on
// the page now, so refs the model was shown before a page's changes still work.
type refBook struct {
	lines map[string]refLine
	now   map[refLine]string
	live  map[string]bool
}

type refLine struct {
	key string
	nth int
}

func (k *refBook) read(snapshot string) {
	if k.lines == nil {
		k.lines = map[string]refLine{}
	}
	k.now, k.live = map[refLine]string{}, map[string]bool{}
	count := map[string]int{}
	for _, line := range strings.Split(snapshot, "\n") {
		ref, key, ok := prompts.PageRefLine(line)
		if !ok {
			continue
		}
		at := refLine{key: key, nth: count[key]}
		count[key]++
		k.lines[ref], k.now[at], k.live[ref] = at, ref, true
	}
}

func (k *refBook) current(ref string) (string, bool) {
	if k.live == nil || k.live[ref] {
		return ref, false
	}
	at, ok := k.lines[ref]
	if !ok {
		return ref, false
	}
	now, ok := k.now[at]
	return now, ok
}

var refKeys = []string{"at", "ref", "target"}

// carry rewrites the refs a call names that are no longer on the page.
func (b *browserTools) carry(call model.FunctionCall) model.FunctionCall {
	if len(call.Arguments) == 0 {
		return call
	}
	var args map[string]any
	if json.Unmarshal(call.Arguments, &args) != nil {
		return call
	}
	carried := map[string]string{}
	var walk func(map[string]any)
	walk = func(m map[string]any) {
		for _, key := range refKeys {
			said, ok := m[key].(string)
			if !ok {
				continue
			}
			bare, prefixed := strings.CutPrefix(strings.TrimSpace(said), "ref=")
			now, moved := b.refs.current(bare)
			if !moved {
				continue
			}
			carried[bare] = now
			if prefixed {
				now = "ref=" + now
			}
			m[key] = now
		}
		for _, value := range m {
			if list, ok := value.([]any); ok {
				for _, item := range list {
					if inner, ok := item.(map[string]any); ok {
						walk(inner)
					}
				}
			}
		}
	}
	walk(args)
	if len(carried) == 0 {
		return call
	}
	data, err := json.Marshal(args)
	if err != nil {
		return call
	}
	if b.extra == nil {
		b.extra = map[string]any{}
	}
	b.extra["carried"] = carried
	call.Arguments = data
	return call
}

// keptPages holds, by step, the snapshots a parked worker's model was last
// shown and the refs they held. A reattached browser numbers its refs afresh,
// so the refs the model holds are read against the page as it is on return.
type keptPages struct {
	mu    sync.Mutex
	steps map[string]keptPage
}

type keptPage struct {
	base, whole string
	refs        refBook
}

func (k *keptPages) put(stepID string, page keptPage) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.steps == nil {
		k.steps = map[string]keptPage{}
	}
	k.steps[stepID] = page
}

func (k *keptPages) get(stepID string) (keptPage, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	page, ok := k.steps[stepID]
	return page, ok
}

func (k *keptPages) drop(stepID string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.steps, stepID)
}

// reread reads the page once without showing it, so the refs of the pages the
// model was shown before a reattach carry to the refs the page has now. It
// reads the page as every snapshot is read, with its addresses, so the lines
// match.
func (b *browserTools) reread(ctx context.Context) {
	if !b.returned {
		return
	}
	b.returned = false
	if snapshot, err := b.readAddressed(ctx); err == nil {
		b.refs.read(snapshot)
	}
}
