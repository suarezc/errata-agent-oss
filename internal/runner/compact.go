package runner

import (
	"encoding/base64"
	"encoding/json"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
)

const EnvWindowTokens = "ERRATA_AGENT_WINDOW_TOKENS"

const DefaultWindowTokens = 100000

const TailTokens = 5000

const MemoCeiling = 2500

const memoHead = "Where this conversation stands, written when the exchanges " +
	"before this note were replaced by it:"

func EstimatedTokens(chars int) int { return estTokens(chars) }

func WindowTokens(items []model.Item) int { return threadTokens(items) }

func IsStateBlock(item model.Item) bool {
	return plainItem(item) && opensWith(item.Text, prompts.LoopStateBlock)
}

func IsClockBlock(item model.Item) bool {
	return plainItem(item) && opensWith(item.Text, prompts.LoopClockBlock)
}

func plainItem(item model.Item) bool {
	return item.Call == nil && item.CallOutput == nil && len(item.Opaque) == 0
}

func opensWith(text, name string) bool {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "<"+name) {
		return false
	}
	rest := text[len(name)+1:]
	return strings.HasPrefix(rest, ">") || strings.HasPrefix(rest, " ")
}

type Window struct {
	Budget int

	mu sync.Mutex

	memo       string
	generation int

	squashing bool

	done *Squash

	// billed is the input count the provider reported for the last request,
	// and sent is the estimate of the items that request held. billed is 0
	// until a request reports a count, and again once a squash is taken.
	billed, sent int
}

type Frozen struct {
	Items []model.Item

	Cutoff int

	Generation int

	Before, Budget int

	// Billed is the provider's count that Before was measured from, 0 when
	// Before is the estimate alone.
	Billed int
}

type Squash struct {
	Memo   string
	Frozen Frozen
}

func (w *Window) tokens() int {
	if w.Budget > 0 {
		return w.Budget
	}
	if raw := strings.TrimSpace(os.Getenv(EnvWindowTokens)); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			return n
		}
	}
	return DefaultWindowTokens
}

func (w *Window) Budgeted() int { return w.tokens() }

func (w *Window) MemoTokens() int { return MemoCeiling }

func (w *Window) tail() int {
	room := w.tokens() - MemoCeiling
	if room < 0 {
		return 0
	}
	if room < TailTokens {
		return room
	}
	return TailTokens
}

func (w *Window) Generation() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.generation
}

func (w *Window) Memo() (string, int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.memo, w.generation
}

func (w *Window) SetMemo(memo string, generation int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.memo, w.generation = memo, generation
}

// Billed records the input tokens the provider reported for a request that
// sent items. A request with no reported count leaves the last count in place.
func (w *Window) Billed(usage *model.Usage, items []model.Item) {
	if usage == nil || usage.InputTokens <= 0 {
		return
	}
	sent := threadTokens(items)
	w.mu.Lock()
	defer w.mu.Unlock()
	w.billed, w.sent = usage.InputTokens, sent
}

// measure returns the window's size in tokens: the provider's count for the
// last request plus the estimate of what changed since, or the estimate alone
// when no count exists. The budget is held against this size.
func (w *Window) measure(items []model.Item) (size, billed int) {
	now := threadTokens(items)
	if w.billed <= 0 {
		return now, 0
	}
	return w.billed + now - w.sent, w.billed
}

func (w *Window) Begin(items []model.Item) (Frozen, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.squashing {
		return Frozen{}, false
	}
	before, billed := w.measure(items)
	if before <= w.tokens() {
		return Frozen{}, false
	}
	cut := cutoffAt(items, w.tail())
	if cut <= 0 {
		return Frozen{}, false
	}
	w.squashing = true
	frozen := Frozen{
		Items:      append([]model.Item(nil), items[:cut]...),
		Cutoff:     cut,
		Generation: w.generation,
		Before:     before,
		Budget:     w.tokens(),
		Billed:     billed,
	}
	return frozen, true
}

func (w *Window) Abandon() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.squashing = false
}

func (w *Window) Finish(memo string, frozen Frozen) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.squashing = false
	memo = strings.TrimSpace(memo)
	if memo == "" || frozen.Generation != w.generation {
		return false
	}
	w.generation++
	w.memo = memo
	w.done = &Squash{Memo: memo, Frozen: frozen}
	return true
}

func (w *Window) Take() (Squash, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.done == nil {
		return Squash{}, false
	}
	done := *w.done
	w.done = nil
	// The caller applies the squash, so the last billed count no longer
	// describes the window.
	w.billed, w.sent = 0, 0
	return done, true
}

func Apply(items []model.Item, squash Squash) []model.Item {
	cut := squash.Frozen.Cutoff
	if cut <= 0 || cut > len(items) {
		return items
	}
	out := make([]model.Item, 0, len(items)-cut+1)
	out = append(out, MemoItem(squash.Memo))
	return append(out, items[cut:]...)
}

func MemoItem(memo string) model.Item {
	return model.UserItem(memoHead + "\n\n" + strings.TrimSpace(memo))
}

func IsMemo(item model.Item) bool {
	return plainItem(item) && strings.HasPrefix(strings.TrimSpace(item.Text), memoHead)
}

func cutoffAt(items []model.Item, keep int) int {
	if keep < 0 {
		keep = 0
	}
	chars, cut := 0, 0
	for i := len(items) - 1; i >= 0; i-- {
		chars += itemChars(items[i])
		if estTokens(chars) > keep {
			cut = i + 1
			break
		}
		cut = i
	}

	for at := cut; at < len(items); at++ {
		if seam(items, at) {
			return at
		}
	}

	for at := cut; at > 0; at-- {
		if seam(items, at) {
			return at
		}
	}
	return 0
}

func seam(items []model.Item, at int) bool {
	if at <= 0 || at >= len(items) {
		return false
	}
	if items[at].CallOutput != nil || len(items[at].Opaque) != 0 {
		return false
	}
	return items[at-1].Call == nil
}

func threadTokens(items []model.Item) int {
	chars := 0
	for _, item := range items {
		chars += itemChars(item)
	}
	return estTokens(chars)
}

func itemChars(item model.Item) int {
	switch {
	case item.Call != nil:
		return len(item.Call.Name) + len(item.Call.Arguments)
	case item.CallOutput != nil:
		return len(item.CallOutput.Output)
	case len(item.Opaque) > 0:
		return opaqueChars(item.Opaque)
	}
	return len(item.Text) + imageChars(item.ImageBase64)
}

// opaqueChars counts a carried web_search_call by its action alone: the
// request resends its results and the provider bills almost nothing for them.
func opaqueChars(raw json.RawMessage) int {
	var carried struct {
		Type   string          `json:"type"`
		Action json.RawMessage `json:"action"`
	}
	if json.Unmarshal(raw, &carried) != nil || carried.Type != "web_search_call" {
		return len(raw)
	}
	return len(carried.Action)
}

func imageChars(base64Bytes string) int {
	if base64Bytes == "" {
		return 0
	}
	return imageTokens(base64Bytes) * 4
}

const (
	visionFit      = 2048
	visionShortest = 768
	visionTile     = 512
	visionBase     = 85
	visionPerTile  = 170
)

const unreadableImageTokens = visionBase + visionPerTile

func imageTokens(base64Bytes string) int {
	config, _, err := image.DecodeConfig(
		base64.NewDecoder(base64.StdEncoding, strings.NewReader(base64Bytes)))
	if err != nil || config.Width <= 0 || config.Height <= 0 {
		return unreadableImageTokens
	}
	return visionTokens(config.Width, config.Height)
}

func visionTokens(width, height int) int {
	w, h := float64(width), float64(height)
	if w > visionFit || h > visionFit {
		scale := visionFit / math.Max(w, h)
		w, h = w*scale, h*scale
	}
	if shortest := math.Min(w, h); shortest > visionShortest {
		scale := visionShortest / shortest
		w, h = w*scale, h*scale
	}
	tiles := math.Ceil(w/visionTile) * math.Ceil(h/visionTile)
	return visionBase + visionPerTile*int(tiles)
}

func estTokens(chars int) int { return (chars + 3) / 4 }
