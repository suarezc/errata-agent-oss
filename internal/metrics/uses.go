package metrics

import (
	"encoding/json"
	"net/url"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

const PressKeyTool = "browser_press_key"

const NavigateTool = "browser_navigate"

type Spelled struct {
	StepID string `json:"stepId,omitempty"`
	Site   string `json:"site,omitempty"`
	Text   string `json:"text"`
	Keys   int    `json:"keys"`
}

type uses struct {
	kind    map[string]string
	profile map[string]string

	site map[string]string

	running map[string]*spelling
}

const metaProfile = "profile"

type spelling struct {
	site string
	keys []rune
}

func newUses(steps []store.Step) *uses {
	out := &uses{
		kind: map[string]string{}, profile: map[string]string{},
		site: map[string]string{}, running: map[string]*spelling{},
	}
	for _, step := range steps {
		out.kind[step.ID] = string(step.Kind)
		if profile, ok := step.Meta[metaProfile].(string); ok {
			out.profile[step.ID] = strings.TrimSpace(profile)
		}
	}
	return out
}

func (u *uses) tool(out *Task, name string) {
	if name = strings.TrimSpace(name); name != "" {
		out.Tools[name]++
	}
}

func (u *uses) credential(out *Task, step, integration string) {
	integration = strings.TrimSpace(integration)
	if integration == "" {
		return
	}
	out.Credentials[integration]++
	kind := u.kind[step]
	if kind == "" {
		return
	}
	if out.CredentialKinds[integration] == nil {
		out.CredentialKinds[integration] = map[string]int{}
	}
	out.CredentialKinds[integration][kind]++
}

func (u *uses) intent(out *Task, step, tool, detail string) {
	tool = strings.TrimSpace(tool)
	if tool != "" {
		out.BrowserTools[tool]++
	}
	u.navigated(step, tool, detail)
	key, single := singleKey(tool, detail)
	if !single {

		u.spelled(out, step)
		return
	}
	out.SingleKeyPresses++
	run := u.running[step]
	if run == nil {
		run = &spelling{site: u.siteOf(step)}
		u.running[step] = run
	}
	run.keys = append(run.keys, key)
}

func (u *uses) navigated(step, tool, detail string) {
	if tool != NavigateTool {
		return
	}
	if host := hostOf(text(argumentsOf(detail)["url"])); host != "" {
		u.site[step] = host
	}
}

func (u *uses) siteOf(step string) string {
	if site := u.site[step]; site != "" {
		return site
	}
	return u.profile[step]
}

func (u *uses) spelled(out *Task, step string) {
	run := u.running[step]
	delete(u.running, step)
	if run == nil || len(run.keys) < 2 {
		return
	}
	out.Spelled = append(out.Spelled, Spelled{
		StepID: step, Site: run.site, Text: string(run.keys), Keys: len(run.keys),
	})
}

func (u *uses) finish(out *Task) {
	steps := make([]string, 0, len(u.running))
	for step := range u.running {
		steps = append(steps, step)
	}
	sort.Strings(steps)
	for _, step := range steps {
		u.spelled(out, step)
	}
}

func singleKey(tool, detail string) (rune, bool) {
	if tool != schema.LocatorPress && tool != PressKeyTool {
		return 0, false
	}
	key := text(argumentsOf(detail)["key"])
	if utf8.RuneCountInString(key) != 1 {
		return 0, false
	}
	at, _ := utf8.DecodeRuneInString(key)
	return at, unicode.IsPrint(at)
}

func argumentsOf(detail string) map[string]any {
	_, arguments, found := strings.Cut(strings.TrimSpace(detail), " ")
	if !found {
		return map[string]any{}
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(arguments), &args); err != nil || args == nil {
		return map[string]any{}
	}
	return args
}

func hostOf(address string) string {
	parsed, err := url.Parse(strings.TrimSpace(address))
	if err != nil {
		return ""
	}
	return parsed.Host
}
