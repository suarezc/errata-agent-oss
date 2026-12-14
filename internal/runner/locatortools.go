package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"errata-agent/internal/browser"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts/parse"
	"errata-agent/internal/prompts/schema"
)

const LocatorCandidates = 8

type attempt struct {
	code string

	expr string

	did string

	what string

	how string

	by string

	at parse.Address

	words string

	stop bool
	gone string
}

func (b *browserTools) locator(ctx context.Context, call model.FunctionCall) (toolOutput, []model.Item, bool) {

	if !schema.IsLocatorTool(call.Name) && call.Name != schema.LookTool &&
		call.Name != schema.VaultFillTool {
		return toolOutput{}, nil, false
	}

	filled, unbound := call, ""
	if call.Name == schema.VaultFillTool {
		filled, unbound = b.vaultFill(ctx, call)
	} else {
		b.expiry = nil
	}
	attempts, refusal := locatorAttemptsIn(filled, b.sensorOn(call))
	if unbound != "" {

		refusal = unbound
	}
	started := time.Now()
	intent := map[string]any{"tool": call.Name, "detail": call.String()}
	if at := givenAddress(call); at != "" {
		intent["at"] = at
	}
	b.said(EventBrowserIntent, intent)
	if refusal != "" || len(attempts) == 0 {
		if refusal == "" {
			refusal = "there is nothing in " + call.Name + " to address the page with"
		}
		b.expiry = nil
		return b.pageAfter(ctx, call, refusal, refusal, started), b.picture, true
	}

	last := b.runLocator(ctx, attempts[0])
	outcome := last.line
	if last.ambiguous && last.expr != "" {
		outcome = b.saidAmbiguous(ctx, last)
	}

	if last.missing {
		b.notOnPage(ctx, call, outcome)
	}

	if last.noticed != nil {
		b.sayNoticed(ctx, call, last.noticed)
	}

	if b.extra == nil {
		b.extra = map[string]any{}
	}
	b.extra["foundBy"] = last.by

	if last.unseen {
		b.extra["sensor"] = SensorUnseen
	}
	if last.at.Given() {
		b.extra["at"] = last.at.String()
	}
	if last.mismatch != "" {
		b.extra["mismatch"] = last.mismatch
	}
	if last.covered != "" {
		b.extra["covered"] = last.covered
	}
	if b.expiry != nil {
		outcome = b.expiryAfter(ctx, last, outcome)
	}
	return b.pageAfter(ctx, call, outcome, last.raw, started), b.picture, true
}

func (b *browserTools) said(eventType string, payload map[string]any) {
	_ = b.runner.Store.Append(eventType, b.eventIDs, b.secrets.ScrubMap(payload))
}

type locatorResult struct {
	ok        bool
	ambiguous bool

	missing bool
	expr    string

	frame string

	line string

	raw string

	text string

	by string

	at parse.Address

	mismatch string

	covered string

	stop bool

	noticed *noticedForm

	unseen bool
}

func (b *browserTools) runLocator(ctx context.Context, try attempt) locatorResult {
	out := locatorResult{expr: try.expr, by: try.by, at: try.at}
	result, err := b.toolbox.Call(ctx, RunCodeTool, map[string]any{"code": try.code})
	switch {
	case err != nil:
		out.raw = err.Error()
	case result.IsError:
		out.raw = result.Text
	default:
		answer := readResolved(result.Text)
		out.ok, out.frame = true, answer.Frame
		out.text = strings.TrimSpace(answer.Value)
		out.line = fmt.Sprintf("%s %s %s", try.did, try.what, foundNote(try.how, out.frame))
		if try.did == "read" {
			out.line = fmt.Sprintf("%s %s%s: %s", try.did, try.what, inFrame(out.frame), out.text)
		}

		if form := noticedBy(out.text); form != nil {
			out.noticed, out.text = form, ""
		}

		if out.text == browser.UnseenValue {
			out.unseen, out.text = true, ""
		}
		return out
	}

	if said := addressMismatch(out.raw); said != "" {
		out.mismatch, out.stop = said, true
		out.line = mismatchLine(try.at, try.words, said)
		return out
	}

	if frames := framesAmbiguous(out.raw); frames != "" {
		out.ambiguous, out.expr = true, ""
		out.line = fmt.Sprintf("%s %s (%s).", try.what, refusalFrames, frames)
		return out
	}
	out.ambiguous = strictViolation(out.raw)
	switch {
	case out.ambiguous:
		out.line = fmt.Sprintf("%s %s", try.what, refusalAmbiguous)
	case locatorMissing(out.raw):
		out.missing = true
		out.line = missingLine(try.what)

		if try.stop {
			out.stop, out.line = true, try.gone
		}

	case coveredBy(out.raw) != "":
		out.covered = coveredBy(out.raw)
		out.line = coveredLine(try.what, out.covered)
	case intercepted(out.raw):

		out.line = coveredLine(try.what, "")
	case actionabilityLine(try.what, out.raw) != "":
		out.line = actionabilityLine(try.what, out.raw)
	default:
		out.line = PlainToolError(try.did, out.raw)
	}
	return out
}

func missingLine(what string) string {
	return fmt.Sprintf("%s %s.", refusalMissing, what)
}

func foundNote(how, frame string) string {
	parts := []string{"1 match"}
	if how != "" {
		parts = append(parts, how)
	}
	if frame != "" {
		parts = append(parts, "in frame "+frame)
	}
	return "(" + strings.Join(parts, ", ") + ")"
}

func inFrame(frame string) string {
	if frame == "" {
		return ""
	}
	return " (in frame " + frame + ")"
}

func (b *browserTools) saidAmbiguous(ctx context.Context, last locatorResult) string {
	code := frameCode(last.expr, fmt.Sprintf(`const n = await l.count(); `+
		`const names = []; for (let i = 0; i < Math.min(n, %d); i++) { `+
		`names.push((await l.nth(i).innerText()).trim().slice(0, 80)); } `+
		`return JSON.stringify({ count: n, names: names });`, LocatorCandidates))
	result, err := b.toolbox.Call(ctx, RunCodeTool, map[string]any{"code": code})
	if err != nil || result.IsError {
		return last.line + "."
	}
	var counted struct {
		Count int      `json:"count"`
		Names []string `json:"names"`
	}
	if json.Unmarshal([]byte(readResolved(result.Text).Value), &counted) != nil {
		return last.line + "."
	}
	var b2 strings.Builder
	fmt.Fprintf(&b2, "%s (%d matches). Counting from 0 they are:", last.line, counted.Count)
	for i, name := range counted.Names {
		fmt.Fprintf(&b2, "\n  %d. %s", i, oneLine(name))
	}
	return b2.String()
}

func locatorAttempts(call model.FunctionCall) ([]attempt, string) {
	return locatorAttemptsIn(call, false)
}

func locatorAttemptsIn(call model.FunctionCall, sensed bool) ([]attempt, string) {

	var shared struct {
		At string `json:"at"`
	}
	if err := json.Unmarshal(call.Arguments, &shared); err != nil {
		return nil, "the arguments of " + call.Name + " are not the object its schema asks " +
			"for: " + err.Error()
	}
	readArgs := func(into any) {
		_ = json.Unmarshal(call.Arguments, into)
	}

	at, refusal := parse.ParseAddress(shared.At)
	if refusal != "" {
		return nil, refusal
	}

	addressed := at.Given()

	switch call.Name {
	case schema.LocatorClick:
		var in schema.ClickArgs
		readArgs(&in)
		in.Role, in.Name = strings.TrimSpace(in.Role), strings.TrimSpace(in.Name)
		if in.Name == "" && !addressed {
			return nil, "click needs the words on the control, or its address as the tree " +
				"shows it."
		}
		what := parse.DescribeControl(quotedName(in.Name), in.Role)
		if in.Name == "" {
			what = "the control at " + at.String()
		}

		body := actBody(clickAct)
		if sensed {
			body = sensedBody(clickAct)
		}
		if tries := addressTries(at, guard{Roles: rolesOf(in.Role), Words: in.Name},
			body, "clicked", what); len(tries) > 0 {
			return tries, ""
		}
		expr := roleExpr(in.Role, in.Name, in.Nth)
		return []attempt{{
			code: statement(expr, body), expr: expr, did: "clicked", what: what,
			by: byRole(in.Role),
		}}, ""

	case schema.LocatorFill:
		var in schema.FillArgs
		readArgs(&in)
		in.Label = strings.TrimSpace(in.Label)
		if in.Label == "" && !addressed {
			return nil, "fill needs the field's label, or its address as the tree shows it."
		}
		what := "the " + quotedName(in.Label) + " field"
		if in.Label == "" {
			what = "the field at " + at.String()
		}
		fill := fmt.Sprintf(".fill(%s, %s)", quoted(in.Text), timeoutArg)
		if tries := addressTries(at, guard{Roles: EditableRoles, Words: in.Label, Labelled: true},
			actBody(fill), "filled", what); len(tries) > 0 {
			return tries, ""
		}
		byLabel := fmt.Sprintf(`page.getByLabel(%s)`, quoted(in.Label))
		return []attempt{{
			code: statement(byLabel, actBody(fill)), expr: byLabel, did: "filled",
			what: what, by: "label",
		}}, ""

	case schema.LocatorType:
		var in schema.TypeArgs
		readArgs(&in)
		if in.Text == "" {
			return nil, "type needs the text to type. The text goes where the cursor " +
				"already is."
		}

		return []attempt{{
			code: fmt.Sprintf(`async (page) => { await page.keyboard.type(%s); `+
				`return 'typed'; }`, quoted(in.Text)),
			did:  "typed",
			what: fmt.Sprintf("%d characters into the focused field", len([]rune(in.Text))),
			by:   "focused",
		}}, ""

	case schema.LocatorSelect:
		var in schema.SelectArgs
		readArgs(&in)
		in.Label, in.Option = strings.TrimSpace(in.Label), strings.TrimSpace(in.Option)
		if in.Option == "" {
			return nil, "select needs the option to choose."
		}
		if in.Label == "" && !addressed {
			return nil, "select needs the dropdown's label and the option to choose."
		}
		choose := fmt.Sprintf(".selectOption({ label: %s }, %s)", quoted(in.Option), timeoutArg)
		did := "chose " + quotedName(in.Option) + " in"
		what := "the " + quotedName(in.Label) + " dropdown"
		if in.Label == "" {
			what = "the dropdown at " + at.String()
		}
		if tries := addressTries(at, guard{Roles: ChooserRoles, Words: in.Label, Labelled: true},
			actBody(choose), did, what); len(tries) > 0 {
			return tries, ""
		}
		expr := fmt.Sprintf(`page.getByLabel(%s)`, quoted(in.Label))
		return []attempt{{
			code: statement(expr, actBody(choose)), expr: expr, did: did, what: what,
			by: "label",
		}}, ""

	case schema.LocatorCheck:
		var in schema.CheckArgs
		readArgs(&in)
		in.Label = strings.TrimSpace(in.Label)
		if in.Label == "" && !addressed {
			return nil, "check needs the control's label, or its address as the tree " +
				"shows it."
		}

		verb, did := ".check("+timeoutArg+")", "ticked"
		if in.To != nil && !*in.To {
			verb, did = ".uncheck("+timeoutArg+")", "unticked"
		}
		what := quotedName(in.Label)
		if in.Label == "" {
			what = "the control at " + at.String()
		}
		if tries := addressTries(at, guard{Roles: TickRoles, Words: in.Label, Labelled: true},
			actBody(verb), did, what); len(tries) > 0 {
			return tries, ""
		}
		expr := fmt.Sprintf(`page.getByLabel(%s)`, quoted(in.Label))
		return []attempt{{
			code: statement(expr, actBody(verb)), expr: expr, did: did, what: what,
			by: "label",
		}}, ""

	case schema.LocatorPress:
		var in schema.PressArgs
		readArgs(&in)
		key := strings.TrimSpace(in.Key)
		if key == "" {
			return nil, "press needs a key: Enter, Escape, ArrowDown."
		}
		code := fmt.Sprintf(`async (page) => { await page.keyboard.press(%s); `+
			`return 'pressed'; }`, quoted(key))

		if sensed && strings.EqualFold(key, SensedKey) {
			code = sensedPress(key)
		}
		return []attempt{{
			code: code, did: "pressed", what: quotedName(key), by: "focused",
		}}, ""

	case schema.LookTool:

		var in schema.LookArgs
		readArgs(&in)
		in.Role, in.Name = strings.TrimSpace(in.Role), strings.TrimSpace(in.Name)
		if in.Name == "" && !addressed {
			return nil, "look needs the words on the thing you want to read, or its " +
				"address as the tree shows it — or nothing at all, for the screen."
		}
		read := `return await l.innerText();`
		what := parse.DescribeControl(quotedName(in.Name), in.Role)
		if in.Name == "" {
			what = "the thing at " + at.String()
		}
		if tries := readAddressTries(at, guard{Roles: rolesOf(in.Role), Words: in.Name},
			read, what); len(tries) > 0 {
			return tries, ""
		}
		expr := roleExpr(in.Role, in.Name, nil)
		return []attempt{{
			code: frameCode(expr, read), expr: expr, did: "read", what: what,
			by: byRole(in.Role),
		}}, ""
	}
	return nil, "there is no tool called " + call.Name
}

func addressTries(at parse.Address, g guard, body, did, what string) []attempt {
	if !at.Given() {
		return nil
	}
	try := addressAttempt(at, g, acting(body), did, what)
	if at.Kind == parse.AddressRef {
		try.stop, try.gone = true, staleRefLine
	}
	return []attempt{try}
}

func readAddressTries(at parse.Address, g guard, read, what string) []attempt {
	if !at.Given() {
		return nil
	}
	try := addressAttempt(at, g, read, "read", what)
	if at.Kind == parse.AddressRef {
		try.stop, try.gone = true, staleRefLine
	}
	return []attempt{try}
}

var (
	EditableRoles = []string{"textbox"}

	ChooserRoles = []string{"combobox", "listbox"}

	TickRoles = []string{"checkbox", "radio"}
)

func rolesOf(role string) []string {
	if role = strings.TrimSpace(role); role != "" {
		return []string{role}
	}
	return nil
}

func byRole(role string) string {
	if strings.TrimSpace(role) == "" {
		return "text"
	}
	return "role"
}

func givenAddress(call model.FunctionCall) string {
	var in struct {
		At string `json:"at"`
	}
	if json.Unmarshal(call.Arguments, &in) != nil {
		return ""
	}
	return strings.TrimSpace(in.At)
}

func roleExpr(role, name string, nth *int64) string {
	expr := fmt.Sprintf(LocatorByText, quoted(name))
	if strings.TrimSpace(role) != "" {
		expr = fmt.Sprintf(LocatorByRole, quoted(role), quoted(name))
	}
	return expr + nthOf(nth)
}

func nthOf(nth *int64) string {
	if nth == nil || *nth < 0 {
		return ""
	}
	return fmt.Sprintf(`.nth(%d)`, *nth)
}

var clickAct = ".click(" + timeoutArg + ")"

func statement(expr, body string) string {
	return frameCode(expr, acting(body))
}

func actBody(action string) string {
	return fmt.Sprintf(`await l%s; return 'done';`, action)
}

func quotedName(name string) string { return `"` + name + `"` }

func locatorMissing(text string) bool {
	if strings.Contains(text, browser.MissingMarker) {
		return true
	}
	lower := strings.ToLower(text)
	for _, phrase := range []string{
		"resolved to 0 elements", "not found", "no element",
	} {
		if strings.Contains(lower, phrase) {
			return true
		}
	}
	return false
}
