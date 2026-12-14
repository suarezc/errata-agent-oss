package runner

import (
	"fmt"
	"strings"

	"errata-agent/internal/browser"
)

const ActionTimeoutMs = 5000

var timeoutArg = fmt.Sprintf("{ timeout: %d }", ActionTimeoutMs)

func acting(body string) string {
	return browser.ActingMarker + ` try { ` + body + ` } catch (e) { ` +
		`const said = String((e && e.message) || e); ` +
		`if (said.indexOf('intercepts pointer events') < 0) throw e; ` +
		`let top = null; ` +
		`try { top = await l.evaluate(` + topOfControl + `); } catch (e2) { } ` +
		`if (!top || top.self) throw e; ` +
		`throw new Error(` + quoted(browser.CoveredMarker) + ` + top.what); }`
}

var topOfControl = `node => { ` +
	`const doc = node.ownerDocument, view = doc.defaultView; ` +
	`const r = node.getBoundingClientRect(); ` +
	`const cx = Math.max(0, r.left + r.width / 2), cy = Math.max(0, r.top + r.height / 2); ` +
	`const top = doc.elementFromPoint(cx, cy); ` +
	`if (!top) return null; ` +
	`if (top === node || node.contains(top) || top.contains(node)) return { self: true }; ` +
	`const tag = (top.tagName || '').toLowerCase(); ` +
	`const role = top.getAttribute('role') || ''; ` +
	`const label = String(top.getAttribute('aria-label') || '').trim(); ` +
	`const text = String(top.innerText || top.textContent || '')` +
	`.replace(/\s+/g, ' ').trim().slice(0, 80); ` +
	`let painted = false; ` +
	`try { const cs = view.getComputedStyle(top); ` +
	`const rgba = String(cs.backgroundColor || '').match(/rgba?\(([^)]+)\)/); ` +
	`const alpha = rgba ? parseFloat((rgba[1].split(',')[3] || '1')) : 0; ` +
	`const image = cs.backgroundImage && cs.backgroundImage !== 'none'; ` +
	`painted = (alpha > 0 || !!image) && parseFloat(cs.opacity || '1') > 0; ` +
	`} catch (e) { } ` +
	`const dialog = role === 'dialog' || tag === 'dialog'; ` +
	`let what = 'a ' + tag + (painted ? ' shading the page' : ' with nothing in it'); ` +
	`if (dialog) { what = 'dialog "' + (label || text || 'in front of the page') + '"'; } ` +
	`else if (tag === 'img') { ` +
	`const alt = String(top.getAttribute('alt') || '').trim(); ` +
	`const src = String(top.getAttribute('src') || '').split('?')[0].split('/').pop() || ''; ` +
	`what = 'an image' + (alt ? ' "' + alt + '"' : (src ? ' (' + src + ')' : '')); } ` +
	`else if (label) { what = 'a ' + tag + ' "' + label + '"'; } ` +
	`else if (text) { what = 'a ' + tag + ' "' + text + '"'; } ` +
	`return { self: false, what: what }; }`

func coveredBy(text string) string {
	_, said, found := strings.Cut(text, browser.CoveredMarker)
	if !found {
		return ""
	}
	return strings.TrimSpace(strings.SplitN(said, "\n", 2)[0])
}

func intercepted(text string) bool {
	return strings.Contains(text, "intercepts pointer events")
}

func coveredLine(what, cover string) string {
	if cover == "" {
		cover = "something drawn on top of it"
	}
	return fmt.Sprintf("%s %s %s.", what, refusalCovered, cover)
}

func actionabilityLine(what, raw string) string {
	switch {
	case strings.Contains(raw, "element is not visible"):
		return fmt.Sprintf("%s %s", what, refusalNotVisible)
	case strings.Contains(raw, "element is not enabled"):
		return fmt.Sprintf("%s %s", what, refusalDisabled)
	case strings.Contains(raw, "element is not stable"):
		return fmt.Sprintf("%s %s", what, refusalUnstable)
	}
	return ""
}
