package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"errata-agent/internal/browser"
)

const (
	RuleDialog = "dialog"

	RuleAlert = "alert"

	RuleNearControl = "near_control"

	RuleChangedLines = "changed_lines"
)

type probeResult struct {
	Dialog      string `json:"dialog"`
	DialogFrame string `json:"dialogFrame"`
	Alert       string `json:"alert"`
	AlertFrame  string `json:"alertFrame"`
	Control     string `json:"control"`
	Timer       string `json:"timer"`

	URL   string `json:"url"`
	Title string `json:"title"`
}

const pageProbe = `async (page) => {
const find = %s;
const cap = t => { t = (t || '').replace(/\s+/g, ' ').trim();
  return t.length > 300 ? t.slice(0, 299) + '…' : t; };
const host = f => { try { const u = f.url() || '';
  return new URL(u).host || u; } catch (e) { return ''; } };
const why = l => l.evaluate(n => {
  const s = getComputedStyle(n);
  if (s.display === 'none') return 'display:none';
  if (s.visibility === 'hidden' || s.visibility === 'collapse') return 'visibility:hidden';
  if (n.hasAttribute('hidden')) return 'hidden attribute';
  if (n.closest('[aria-hidden="true"]')) return 'aria-hidden';
  if (s.opacity === '0') return 'opacity:0';
  const r = n.getBoundingClientRect();
  if (r.width === 0 || r.height === 0) return 'zero size';
  const t = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
  if (t && t !== n && !n.contains(t) && !t.contains(n)) return 'covered';
  return '';
}).catch(() => '');
const words = l => l.evaluate(n => {
  const flat = e => ((e && (e.innerText || e.textContent)) || '').replace(/\s+/g, ' ').trim();
  const own = flat(n);
  if (own.length >= 40) return own;
  const up = flat(n.parentElement);
  return up && up.length <= 300 ? up : own;
}).catch(() => '');
const near = l => l.evaluate(n => {
  const flat = e => ((e && (e.innerText || e.textContent)) || '').replace(/\s+/g, ' ').trim();
  let box = n;
  for (let i = 0; i < 3 && box.parentElement; i++) {
    box = box.parentElement;
    const t = flat(box);
    if (t.length >= 40 && t.length <= 300) return t;
  }
  return flat(n);
}).catch(() => '');
const out = { dialog: '', dialogFrame: '', alert: '', alertFrame: '', control: '',
  timer: '', url: '', title: '' };
try { out.url = page.url() || ''; } catch (e) {}
try { out.title = await page.title(); } catch (e) {}
for (const f of page.frames()) {
  const where = f === page.mainFrame() ? '' : host(f);
  if (!out.dialog) {
    try {
      const d = f.locator('[role="dialog"],[role="alertdialog"],dialog[open],[aria-modal="true"]');
      const n = await d.count();
      for (let i = n - 1; i >= 0 && !out.dialog; i--) {
        const one = d.nth(i);
        if (!(await one.isVisible().catch(() => false))) continue;
        if (await why(one)) continue;
        out.dialog = cap(await words(one));
        out.dialogFrame = where;
      }
    } catch (e) {}
  }
  if (!out.alert) {
    try {
      const a = f.locator('[role="alert"],[role="alertdialog"],[role="status"],' +
        '[aria-live="assertive"],[aria-live="polite"]');
      const n = await a.count();
      for (let i = 0; i < n && i < 8 && !out.alert; i++) {
        const one = a.nth(i);
        if (!(await one.isVisible().catch(() => false))) continue;
        if (await why(one)) continue;
        const said = cap(await words(one));
        if (!said) continue;
        out.alert = said;
        out.alertFrame = where;
      }
    } catch (e) {}
  }
  if (!out.control && find) {
    try {
      const c = find(f);
      if (await c.count() === 1 && await c.first().isVisible().catch(() => false)) {
        out.control = cap(await near(c.first()));
      }
    } catch (e) {}
  }
  if (!out.timer) {
    try {
      const body = await f.evaluate(() => ((document.body && document.body.innerText) || '')
        .replace(/\s+/g, ' '));
      const m = body.match(/([^.!?]{0,40}?(?:book soon|expires?|expiring|remaining|left)[^0-9]{0,30}\d{1,2}:\d{2})/i)
        || body.match(/(\d{1,2}:\d{2}\s*(?:remaining|left|to go))/i);
      if (m) out.timer = cap(m[1]);
    } catch (e) {}
  }
}
return JSON.stringify({ errata: true, frame: out.dialogFrame, value: JSON.stringify(out) });
}`

func pageCode(finder string) string {
	if strings.TrimSpace(finder) == "" {
		return fmt.Sprintf(pageProbe, "null")
	}
	return fmt.Sprintf(pageProbe, "page => "+finder)
}

func dialogCode() string {
	return fmt.Sprintf(pageProbe, "null")
}

func readProbe(ctx context.Context, toolbox browser.Toolbox, code string) (probeResult, error) {
	value, err := readThrough(ctx, toolbox, code)
	if err != nil {
		return probeResult{}, err
	}
	var probe probeResult
	if err := json.Unmarshal([]byte(strings.TrimSpace(value)), &probe); err != nil {
		return probeResult{}, errors.New("the page's answer could not be read: " +
			oneLine(err.Error()))
	}
	return probe, nil
}
