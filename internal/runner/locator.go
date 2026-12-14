package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"errata-agent/internal/browser"
	"errata-agent/internal/mcp"
)

const RunCodeTool = "browser_run_code_unsafe"

const LocatorByRole = `page.getByRole(%s, { name: %s, exact: false })`

const LocatorByText = `page.getByText(%s)`

const framesMarker = "several frames match: "

var acrossFrames = `async (page) => { ` +
	`const find = page => %s; ` +
	`const act = async l => { %s }; ` +
	`const host = f => { try { const u = f.url() || ''; ` +
	`return new URL(u).host || u; } catch (e) { return ''; } }; ` +
	`const named = f => host(f) || 'an unnamed frame'; ` +
	`const count = async r => { try { return await find(r).count(); } catch (e) { return 0; } }; ` +
	`let root = page, frame = '', hits = []; ` +
	`if (await count(page) === 0) { for (const f of page.frames()) { ` +
	`if (f === page.mainFrame()) continue; ` +
	`const n = await count(f); if (n === 0) continue; ` +
	`hits.push(named(f) + ' (' + n + ')'); ` +
	`if (root === page) { root = f; frame = named(f); } } ` +
	`if (hits.length > 1) { throw new Error(` + quoted(framesMarker) + ` + hits.join(', ')); } ` +
	`if (hits.length === 0) { throw new Error(` + quoted(browser.MissingMarker) + `); } } ` +
	`const value = await act(find(root)); ` +
	`return JSON.stringify({ errata: true, frame: frame, ` +
	`value: value === undefined || value === null ? '' : String(value) }); }`

const PressAct = `await l.click(); return 'clicked';`

func IsPress(code string) bool { return strings.Contains(code, PressAct) }

func frameCode(expr, act string) string {
	return fmt.Sprintf(acrossFrames, expr, act)
}

type resolved struct {
	Errata bool   `json:"errata"`
	Frame  string `json:"frame"`
	Value  string `json:"value"`
}

func readResolved(text string) resolved {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)

		line = strings.TrimSpace(strings.TrimPrefix(line, "### Result"))
		if strings.HasPrefix(line, `"`) {
			var unquoted string
			if json.Unmarshal([]byte(line), &unquoted) == nil {
				line = strings.TrimSpace(unquoted)
			}
		}
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var out resolved
		if json.Unmarshal([]byte(line), &out) == nil && out.Errata {
			return out
		}
	}
	return resolved{Value: strings.TrimSpace(text)}
}

func framesAmbiguous(text string) string {
	_, said, found := strings.Cut(text, framesMarker)
	if !found {
		return ""
	}
	return strings.TrimSpace(strings.SplitN(said, "\n", 2)[0])
}

func quoted(value string) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return `""`
	}
	return string(encoded)
}

func readThrough(ctx context.Context, toolbox browser.Toolbox, code string) (string, error) {
	result, err := toolbox.Call(ctx, RunCodeTool, map[string]any{"code": code})
	if err != nil {
		return "", err
	}
	if result.IsError {
		return "", errors.New(oneLine(result.Text))
	}
	return readResolved(result.Text).Value, nil
}

func strictViolation(text string) bool {
	return strings.Contains(strings.ToLower(text), "strict mode violation")
}

func named(tools []mcp.Tool, name string) bool {
	for _, tool := range tools {
		if tool.Name == name {
			return true
		}
	}
	return false
}
