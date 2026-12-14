package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"errata-agent/internal/browser"
	"errata-agent/internal/prompts/parse"
)

const EventBrowserAddressed = "browser.addressed"

const AddressAttribute = "data-testid"

const AddressChars = 64

const AddressRefs = 300

const AddressTimeout = 1500

var refOnLine = regexp.MustCompile(`\[ref=([^\]\s]+)\]`)

func AddressCode(refs []string) string {
	list, err := json.Marshal(refs)
	if err != nil {
		return ""
	}
	return browser.AddressMarker + ` async (page) => { ` +
		`const refs = ` + string(list) + `; ` +
		`const out = {}; ` +
		`await Promise.all(refs.map(async ref => { try { ` +
		`const got = await page.locator('aria-ref=' + ref).first().evaluate(` +
		`node => ({ ` + addressFields + ` }), ` +
		`undefined, { timeout: ` + fmt.Sprint(AddressTimeout) + ` }); ` +
		`if (got && (got.id || got.name || got.testid)) out[ref] = got; ` +
		`} catch (e) {} })); ` +
		`return JSON.stringify({ errata: true, frame: '', value: JSON.stringify(out) }); }`
}

var addressFields = `id: node.id || '', ` +
	`name: (node.getAttribute && node.getAttribute('name')) || '', ` +
	`testid: (node.getAttribute && node.getAttribute(` + quoted(AddressAttribute) + `)) || ''`

func RefsOn(snapshot string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, found := range refOnLine.FindAllStringSubmatch(snapshot, -1) {
		if ref := found[1]; !seen[ref] {
			seen[ref] = true
			out = append(out, ref)
		}
	}
	return out
}

type address struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	TestID string `json:"testid"`

	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	W     float64 `json:"w"`
	H     float64 `json:"h"`
	In    bool    `json:"in"`
	Shown bool    `json:"shown"`
}

func (a address) pick(shared map[string]bool) (parse.Address, bool) {
	for _, try := range []parse.Address{
		{Kind: parse.AddressID, Value: strings.TrimSpace(a.ID)},
		{Kind: parse.AddressName, Value: strings.TrimSpace(a.Name)},
		{Kind: parse.AddressTestID, Value: strings.TrimSpace(a.TestID)},
	} {
		if try.Value == "" || len([]rune(try.Value)) > AddressChars {
			continue
		}
		if try.Kind != parse.AddressID && shared[try.Kind+"="+try.Value] {
			continue
		}
		return try, true
	}
	return parse.Address{}, false
}

func sharedValues(found map[string]address) map[string]bool {
	counted := map[string]int{}
	for _, a := range found {
		if value := strings.TrimSpace(a.Name); value != "" {
			counted[parse.AddressName+"="+value]++
		}
		if value := strings.TrimSpace(a.TestID); value != "" {
			counted[parse.AddressTestID+"="+value]++
		}
	}
	out := map[string]bool{}
	for value, n := range counted {
		if n > 1 {
			out[value] = true
		}
	}
	return out
}

func Annotate(snapshot string, found map[string]address) string {
	if len(found) == 0 || snapshot == "" {
		return snapshot
	}
	shared := sharedValues(found)
	lines := strings.Split(snapshot, "\n")
	for i, line := range lines {
		where := refOnLine.FindStringSubmatchIndex(line)
		if where == nil {
			continue
		}
		at, ok := found[line[where[2]:where[3]]].pick(shared)
		if !ok {
			continue
		}
		lines[i] = line[:where[1]] + " [" + at.String() + "]" + line[where[1]:]
	}
	return strings.Join(lines, "\n")
}

type AddressCost struct {
	Refs  int
	Found int
	MS    int64
	Err   string
}

func (b *browserTools) addressed(ctx context.Context, snapshot string) (string, AddressCost) {
	refs := RefsOn(snapshot)
	cost := AddressCost{Refs: len(refs)}
	if len(refs) == 0 || b.toolbox == nil {
		return snapshot, cost
	}
	if len(refs) > AddressRefs {
		refs = refs[:AddressRefs]
	}
	started := time.Now()
	value, err := readThrough(ctx, b.toolbox, AddressCode(refs))
	cost.MS = time.Since(started).Milliseconds()
	if err != nil {
		cost.Err = oneLine(err.Error())
		return snapshot, cost
	}
	found, err := addressesIn(value)
	if err != nil {
		cost.Err = "the addresses did not come back as a map: " + oneLine(err.Error())
		return snapshot, cost
	}
	cost.Found = len(found)
	return Annotate(snapshot, found), cost
}

func (b *browserTools) readAddressed(ctx context.Context) (string, error) {
	snapshot, err := readSnapshot(ctx, b.toolbox)
	if err != nil {
		return snapshot, err
	}
	annotated, cost := b.addressed(ctx, snapshot)
	b.said(EventBrowserAddressed, map[string]any{
		"refs": cost.Refs, "found": cost.Found, "ms": cost.MS, "error": cost.Err,
	})
	return annotated, nil
}

const mismatchMarker = "the address points at: "

func addressExpr(at parse.Address) string {
	switch at.Kind {
	case parse.AddressID:
		return fmt.Sprintf("page.locator(%s)", quoted("[id="+quoted(at.Value)+"]"))
	case parse.AddressName:
		return fmt.Sprintf("page.locator(%s)", quoted("[name="+quoted(at.Value)+"]"))
	case parse.AddressTestID:
		return fmt.Sprintf("page.getByTestId(%s)", quoted(at.Value))
	case parse.AddressRef:
		return fmt.Sprintf("page.locator(%s)", quoted("aria-ref="+at.Value))
	}
	return ""
}

type guard struct {
	Roles []string

	Words string

	Labelled bool
}

func (g guard) on() bool {
	return strings.TrimSpace(g.Words) != "" && len(g.Roles) > 0
}

func guardedAct(g guard, action string) string {
	if !g.on() {
		return action
	}
	words := strings.Join(strings.Fields(g.Words), " ")
	var b strings.Builder

	fmt.Fprintf(&b, "%s%s */ ", browser.GuardMarker, quoted(words))
	b.WriteString(`const tally = async loc => { try { return await loc.count(); } ` +
		`catch (e) { return 0; } }; `)
	b.WriteString(`let okRole = 0, hasName = 0, hit = 0; `)
	for _, role := range g.Roles {
		fmt.Fprintf(&b, `okRole += await tally(l.and(root.getByRole(%s))); `, quoted(role))
		fmt.Fprintf(&b, `hasName += await tally(l.and(root.getByRole(%s, { name: /./ }))); `,
			quoted(role))
		fmt.Fprintf(&b, `hit += await tally(l.and(root.getByRole(%s, { name: %s, `+
			`exact: false }))); `, quoted(role), quoted(words))
	}

	if g.Labelled {
		fmt.Fprintf(&b, `hit += await tally(l.and(root.getByLabel(%s))); `, quoted(words))
		fmt.Fprintf(&b, `hit += await tally(l.and(root.getByPlaceholder(%s))); `, quoted(words))
	}
	b.WriteString(`if (okRole === 1 && hasName === 1 && hit === 0) { ` +
		`const points = await l.evaluate(n => { ` +
		`const kind = n.getAttribute('role') || n.tagName.toLowerCase(); ` +
		`const said = String(n.getAttribute('aria-label') || n.getAttribute('placeholder') ` +
		`|| n.value || n.innerText || '').trim().replace(/\s+/g, ' ').slice(0, 80); ` +
		`return said ? kind + ' "' + said + '"' : kind; ` +
		`}).catch(() => 'another control'); `)
	fmt.Fprintf(&b, `throw new Error(%s + points); } `, quoted(mismatchMarker))
	b.WriteString(action)
	return b.String()
}

func addressMismatch(text string) string {
	_, said, found := strings.Cut(text, mismatchMarker)
	if !found {
		return ""
	}
	return strings.TrimSpace(strings.SplitN(said, "\n", 2)[0])
}

func mismatchLine(at parse.Address, words, said string) string {
	return fmt.Sprintf("%s %s points at %s, and you named %s.",
		refusalMismatch, at.String(), said, quotedName(words))
}

const staleRefLine = "that ref is from a page you are no longer on."

func addressAttempt(at parse.Address, g guard, action, did, what string) attempt {
	expr := addressExpr(at)
	return attempt{
		code: frameCode(expr, guardedAct(g, action)), expr: expr, did: did, what: what,
		how: "at " + at.String(), by: at.Kind, at: at, words: g.Words,
	}
}

func addressesIn(text string) (map[string]address, error) {
	var firstErr error
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		found := map[string]address{}
		if err := json.Unmarshal([]byte(line), &found); err == nil {
			return found, nil
		} else if firstErr == nil {
			firstErr = err
		}
	}
	if firstErr == nil {
		firstErr = fmt.Errorf("no JSON object on any line of %q", oneLine(text))
	}
	return nil, firstErr
}
