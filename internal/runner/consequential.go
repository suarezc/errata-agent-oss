package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"errata-agent/internal/browser"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
)

const EventPressNoticed = "press.noticed"

const SensorUnseen = "could not look"

const formOwner = `const form = node.form || (node.closest && node.closest('form')); ` +
	`const tag = String(node.tagName || '').toUpperCase(); `

const formSaid = `action: form ? String(form.getAttribute('action') || '') : '', ` +
	`method: form ? String(form.getAttribute('method') || '') : ''`

const SubmitProbe = `node => { ` + formOwner +
	`const type = String((node.getAttribute && node.getAttribute('type')) || '')` +
	`.toLowerCase(); ` +
	`const submits = (tag === 'BUTTON' && (type === '' || type === 'submit')) || ` +
	`(tag === 'INPUT' && (type === 'submit' || type === 'image')); ` +
	`return { inForm: !!form, submits: submits, ` + formSaid + ` }; }`

const FocusedProbe = `() => { ` +
	`let node = document.activeElement; ` +
	`for (let i = 0; i < 4 && node && ` +
	`(node.tagName === 'IFRAME' || node.tagName === 'FRAME'); i++) { ` +
	`try { node = node.contentDocument.activeElement; } catch (e) { break; } } ` +
	`if (!node) return null; ` + formOwner +
	`return { inForm: !!form, submits: tag !== 'TEXTAREA', ` + formSaid + ` }; }`

func sensedBody(action string) string {
	return fmt.Sprintf(`const form = await l.evaluate(%s, undefined, %s)`+
		`.catch(() => null); `+
		`await l%s; `+
		`if (!form) return %s; `+
		`return form.inForm && form.submits ? %s + JSON.stringify(form) : 'done';`,
		SubmitProbe, timeoutArg, action,
		quoted(browser.UnseenValue), quoted(browser.SubmitsValue))
}

func sensedPress(key string) string {
	return fmt.Sprintf(`async (page) => { `+
		`const form = await page.evaluate(%s).catch(() => null); `+
		`await page.keyboard.press(%s); `+
		`if (!form) return %s; `+
		`return form.inForm && form.submits ? %s + JSON.stringify(form) : 'pressed'; }`,
		FocusedProbe, quoted(key), quoted(browser.UnseenValue),
		quoted(browser.SubmitsValue))
}

const SensedKey = "Enter"

type noticedForm struct {
	Action string `json:"action"`
	Method string `json:"method"`
}

func noticedBy(value string) *noticedForm {
	said, found := strings.CutPrefix(value, browser.SubmitsValue)
	if !found {
		return nil
	}
	out := &noticedForm{}
	if json.NewDecoder(strings.NewReader(said)).Decode(out) != nil {
		return &noticedForm{}
	}
	return out
}

func (b *browserTools) sensorOn(call model.FunctionCall) bool {
	if !b.step.Consequential {
		return false
	}
	return schema.Flagged(call.Name, schema.Submits)
}

func (b *browserTools) sayNoticed(ctx context.Context, call model.FunctionCall, form *noticedForm) {
	var in struct {
		Role string `json:"role"`
		Name string `json:"name"`
		Key  string `json:"key"`
	}
	_ = json.Unmarshal(call.Arguments, &in)
	payload := map[string]any{
		"step": b.step.ID, "tool": call.Name,
		"role": strings.TrimSpace(in.Role), "name": strings.TrimSpace(in.Name),
		"host": b.hostHere(ctx),
		"form": map[string]any{"action": form.Action, "method": form.Method},
	}
	if key := strings.TrimSpace(in.Key); key != "" {
		payload["key"] = key
	}
	b.said(EventPressNoticed, payload)
}
