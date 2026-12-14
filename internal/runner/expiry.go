package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"errata-agent/internal/browser"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts/parse"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/vault"
)

type expiryFill struct {
	expiry vault.Expiry
	shape  vault.FieldShape
	fill   vault.ExpiryFill
	expr   string
	label  string
	at     parse.Address
}

func (b *browserTools) expiryCall(ctx context.Context, call model.FunctionCall,
	in schema.VaultFillArgs) (model.FunctionCall, string) {

	held := b.runner.Vault
	expiry, onFile := vault.Expiry{}, false
	if held != nil {
		expiry, onFile = held.Expiry(in.Name)
	}
	if !onFile {
		_ = b.runner.Store.Append(vault.EventRefused, b.eventIDs, map[string]any{
			"kind": in.Kind, "name": in.Name, "field": in.Field,
			"stepId": b.step.ID, "reason": "nothing on file",
		})
		return call, nothingOnFile(in.Kind, in.Name, in.Field)
	}
	at, refusal := parse.ParseAddress(in.At)
	if refusal != "" {
		return call, refusal
	}
	expr := expiryExpr(at, in.Label)
	if expr == "" {
		return call, "fill needs the field's label, or its address as the tree shows it."
	}
	shape := b.fieldShape(ctx, expr)
	fill, err := vault.RenderExpiry(expiry, shape)
	if err != nil {
		return call, PlainToolError(schema.VaultFillTool, err.Error())
	}
	b.expiry = &expiryFill{
		expiry: expiry, shape: shape, fill: fill, expr: expr, label: in.Label, at: at,
	}
	return expiryTyped(call, in, fill)
}

func expiryExpr(at parse.Address, label string) string {
	if at.Given() {
		return addressExpr(at)
	}
	if label = strings.TrimSpace(label); label != "" {
		return fmt.Sprintf(`page.getByLabel(%s)`, quoted(label))
	}
	return ""
}

func expiryTyped(call model.FunctionCall, in schema.VaultFillArgs,
	fill vault.ExpiryFill) (model.FunctionCall, string) {

	var arguments any = schema.FillArgs{Label: in.Label, Text: fill.Text, At: in.At}
	name := schema.LocatorFill
	if fill.Chose {
		arguments = schema.SelectArgs{Label: in.Label, Option: fill.Option, At: in.At}
		name = schema.LocatorSelect
	}
	typed, err := json.Marshal(arguments)
	if err != nil {
		return call, PlainToolError(schema.VaultFillTool, err.Error())
	}
	call.Name, call.Arguments = name, typed
	return call, ""
}

const ShapeTimeoutMs = 1500

func (b *browserTools) fieldShape(ctx context.Context, expr string) vault.FieldShape {
	read, err := readThrough(ctx, b.toolbox, shapeCode(expr))
	if err != nil {
		return vault.FieldShape{}
	}
	var shape vault.FieldShape
	if json.Unmarshal([]byte(strings.TrimSpace(read)), &shape) != nil {
		return vault.FieldShape{}
	}
	return shape
}

func shapeCode(expr string) string {
	return browser.ShapeMarker + " " + frameCode(expr, shapeBody)
}

var shapeBody = `const got = await l.first().evaluate(node => { ` +
	`const at = name => (node.getAttribute && node.getAttribute(name)) || ''; ` +
	`const tag = String(node.tagName || '').toLowerCase(); ` +
	`const named = () => { try { ` +
	`if (node.id) { const found = node.ownerDocument.querySelector(` +
	`'label[for=' + JSON.stringify(node.id) + ']'); ` +
	`if (found) return String(found.textContent || '').trim(); } ` +
	`const around = node.closest && node.closest('label'); ` +
	`return around ? String(around.textContent || '').trim() : ''; ` +
	`} catch (e) { return ''; } }; ` +
	`const options = tag === 'select' ? Array.from(node.options || []).map(o => (` +
	`{ value: String(o.value || ''), text: String(o.text || '').trim() })) : []; ` +
	`return { tag: tag, type: String(node.type || ''), ` +
	`maxLength: Number(at('maxlength') || 0), autocomplete: at('autocomplete'), ` +
	`placeholder: at('placeholder'), pattern: at('pattern'), aria: at('aria-label'), ` +
	`name: at('name'), id: String(node.id || ''), label: named(), ` +
	`value: String(node.value || ''), options: options }; ` +
	`}, undefined, { timeout: ` + fmt.Sprint(ShapeTimeoutMs) + ` }); ` +
	`return JSON.stringify(got);`

func readBackCode(expr string) string {
	return browser.ReadBackMarker + " " + frameCode(expr,
		`return String(await l.first().inputValue({ timeout: `+
			fmt.Sprint(ShapeTimeoutMs)+` }));`)
}

func (b *browserTools) expiryAfter(ctx context.Context, last locatorResult,
	outcome string) string {

	held := b.expiry
	b.expiry = nil
	if held == nil {
		return outcome
	}
	if b.extra == nil {
		b.extra = map[string]any{}
	}
	b.extra["expiry"] = held.fill.Format
	if held.fill.Part != vault.ExpiryWhole {
		b.extra["expiryPart"] = held.fill.Part
	}
	if !last.ok {
		b.extra["expiryCheck"] = ExpiryUntried
		return outcome
	}

	landed, err := b.expiryLanded(ctx, held, held.fill)
	switch {
	case err != nil:
		b.extra["expiryCheck"] = ExpiryUnread
		return outcome + " " + expiryUnreadLine(held.fill)
	case landed:
		b.extra["expiryCheck"] = ExpiryMatched
		return outcome + " " + expiryLandedLine(held.fill)
	}

	next, more := vault.NextExpiryFill(held.expiry, held.shape, held.fill)
	if !more {
		b.extra["expiryCheck"] = ExpiryMismatch
		return outcome + " " + expiryWrongLine(held.fill, nil)
	}
	b.extra["expiryRetried"] = next.Format
	again := b.expiryAgain(ctx, held, next)
	if !again.ok {
		b.extra["expiryCheck"] = ExpiryMismatch
		return outcome + " " + expiryWrongLine(held.fill, &next)
	}
	landed, err = b.expiryLanded(ctx, held, next)
	switch {
	case err != nil:
		b.extra["expiryCheck"] = ExpiryUnread
		return outcome + " " + expiryUnreadLine(next)
	case landed:
		b.extra["expiryCheck"] = ExpiryRetried
		return outcome + " " + expiryRetriedLine(held.fill, next)
	}
	b.extra["expiryCheck"] = ExpiryMismatch
	return outcome + " " + expiryWrongLine(held.fill, &next)
}

const (
	ExpiryMatched = "matched"

	ExpiryRetried = "retried"

	ExpiryMismatch = "mismatch"

	ExpiryUnread = "unread"

	ExpiryUntried = "untried"
)

func (b *browserTools) expiryLanded(ctx context.Context, held *expiryFill,
	fill vault.ExpiryFill) (bool, error) {

	read, err := readThrough(ctx, b.toolbox, readBackCode(held.expr))
	if err != nil {
		return false, err
	}
	b.secrets.Keep(strings.TrimSpace(read))
	return vault.ExpiryLanded(held.expiry, fill, read), nil
}

func (b *browserTools) expiryAgain(ctx context.Context, held *expiryFill,
	fill vault.ExpiryFill) locatorResult {

	if fill.Text != "" {
		b.secrets.Keep(fill.Text)
	}
	if fill.ByValue {
		return b.runLocator(ctx, chooseByValue(held, fill))
	}
	call, refusal := expiryTyped(model.FunctionCall{}, schema.VaultFillArgs{
		Label: held.label, At: held.at.String(),
	}, fill)
	if refusal != "" {
		return locatorResult{}
	}
	attempts, said := locatorAttemptsIn(call, false)
	if said != "" || len(attempts) == 0 {
		return locatorResult{}
	}
	return b.runLocator(ctx, attempts[0])
}

func chooseByValue(held *expiryFill, fill vault.ExpiryFill) attempt {
	choose := fmt.Sprintf(".selectOption(%s, %s)", quoted(fill.Value), timeoutArg)
	what := "the " + quotedName(held.label) + " dropdown"
	if held.label == "" {
		what = "the dropdown at " + held.at.String()
	}
	return attempt{
		code: statement(held.expr, actBody(choose)), expr: held.expr,
		did: "chose the " + fill.Part + " by its value in", what: what, by: "value",
	}
}

func expiryAs(fill vault.ExpiryFill) string {
	if fill.Part == vault.ExpiryWhole {
		return fill.Format
	}
	return fill.Format + " (the " + fill.Part + " on its own)"
}

func expiryWhat(fill vault.ExpiryFill) string {
	if fill.Part == vault.ExpiryWhole {
		return "expiry"
	}
	return fill.Part
}

func expiryLandedLine(fill vault.ExpiryFill) string {
	return fmt.Sprintf("The expiry went in as %s, and the field reads back as the %s "+
		"on file.", expiryAs(fill), expiryWhat(fill))
}

func expiryRetriedLine(first, second vault.ExpiryFill) string {
	return fmt.Sprintf("The field would not hold the expiry as %s, so it went in as "+
		"%s, and the field now reads back as the %s on file.",
		expiryAs(first), expiryAs(second), expiryWhat(second))
}

func expiryWrongLine(first vault.ExpiryFill, second *vault.ExpiryFill) string {
	tried := "as " + expiryAs(first)
	if second != nil {
		tried = "as " + expiryAs(first) + ", then as " + expiryAs(*second)
	}
	return fmt.Sprintf("The expiry went in %s, and the field reads back as something "+
		"else. It does not hold the expiry.", tried)
}

func expiryUnreadLine(fill vault.ExpiryFill) string {
	return fmt.Sprintf("The expiry went in as %s. Reading the field back failed, so "+
		"nothing here proves it landed.", expiryAs(fill))
}
