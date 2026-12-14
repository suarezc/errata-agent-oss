package contract

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"errata-agent/internal/browser"
	"errata-agent/internal/mcp"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/parse"
	"errata-agent/internal/prompts/schema"
)

func live(t *testing.T) map[string]model.ToolDef {
	t.Helper()
	out := map[string]model.ToolDef{}
	add := func(defs ...model.ToolDef) {
		for _, def := range defs {
			if was, seen := out[def.Name]; seen &&
				string(was.Parameters) != string(def.Parameters) {
				t.Errorf("%s is offered with two different shapes:\n%s\n---\n%s",
					def.Name, was.Parameters, def.Parameters)
			}
			out[def.Name] = def
		}
	}

	add(schema.Every()...)
	add(schema.BrowserOpenDef(), schema.TellDef(), schema.WriteDef())

	add(schema.BrowserToolDefs(browser.DefaultFakeTools)...)
	add(schema.LocatorDefs()...)
	add(schema.LookDef())
	add(schema.CredentialDefs()...)
	add(schema.VaultDefs()...)
	add(schema.ReadTool.ToolDef(), schema.SearchRecordTool.ToolDef())
	return out
}

var scripted = regexp.MustCompile(`model\.Calls\(\s*([^,]+),\s*` + "`")

type fixture struct {
	file string
	line int
	tool string
	args string
}

var byConstant = map[string]string{
	"schema.Web":          schema.Web,
	"schema.SearchRecord": schema.SearchRecord,
	"schema.Read":         schema.Read,
	"schema.WriteTool":    schema.WriteTool,
	"schema.LookTool":     schema.LookTool,
}

func fixtures(t *testing.T) []fixture {
	t.Helper()
	root := ".."
	out := []fixture{}
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		text := string(raw)
		for _, m := range scripted.FindAllStringSubmatchIndex(text, -1) {
			name := strings.TrimSpace(text[m[2]:m[3]])
			args, ok := rawString(text, m[1]-1)
			if !ok {
				continue
			}
			if literal, quoted := strconvUnquote(name); quoted {
				name = literal
			} else if mapped, known := byConstant[name]; known {
				name = mapped
			} else {
				continue
			}
			out = append(out, fixture{
				file: path, line: 1 + strings.Count(text[:m[0]], "\n"),
				tool: name, args: args,
			})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) < 50 {
		t.Fatalf("only %d scripted calls found — the scan is not finding them", len(out))
	}
	return out
}

func rawString(text string, open int) (string, bool) {
	if open >= len(text) || text[open] != '`' {
		return "", false
	}
	var b strings.Builder
	i := open + 1
	for {
		end := strings.IndexByte(text[i:], '`')
		if end < 0 {
			return "", false
		}
		b.WriteString(text[i : i+end])
		i += end + 1

		rest := strings.TrimLeft(text[i:], " \t\n")
		if !strings.HasPrefix(rest, "+") {
			return b.String(), true
		}
		next := strings.IndexByte(text[i:], '`')
		if next < 0 {
			return "", false
		}

		switch built := b.String(); {
		case insideString(built):
			b.WriteString("x")
		case endsAtAValue(built):

			b.WriteString(`"x"`)
		}
		i += next + 1
	}
}

func insideString(text string) bool {
	open, escaped := false, false
	for _, r := range text {
		switch {
		case escaped:
			escaped = false
		case r == '\\':
			escaped = true
		case r == '"':
			open = !open
		}
	}
	return open
}

func endsAtAValue(text string) bool {
	trimmed := strings.TrimRight(text, " \t\n")
	if trimmed == "" {
		return false
	}

	switch trimmed[len(trimmed)-1] {
	case ':', '[':
		return true
	}
	return false
}

func strconvUnquote(text string) (string, bool) {
	if len(text) >= 2 && text[0] == '"' && text[len(text)-1] == '"' {
		var out string
		if json.Unmarshal([]byte(text), &out) == nil {
			return out, true
		}
	}
	return "", false
}

func TestEveryScriptedCallFitsTheSchemaItNames(t *testing.T) {
	defs := live(t)
	checked := 0
	for _, f := range fixtures(t) {

		if d, ours := schema.Of(f.tool); ours && len(d.Raw) > 0 {
			continue
		}
		def, known := defs[f.tool]
		if !known {

			if !strings.HasPrefix(f.tool, "browser_") {
				t.Errorf("%s:%d: %s is not a tool this product offers", f.file, f.line, f.tool)
			}
			continue
		}
		args := json.RawMessage(strings.TrimSpace(f.args))
		if !json.Valid(args) {
			t.Errorf("%s:%d: the arguments of %s are not JSON: %s", f.file, f.line, f.tool, args)
			continue
		}
		checked++
		if wrong := misfit(def, f.tool, args); wrong != "" {
			t.Errorf("%s:%d: %s", f.file, f.line, wrong)
		}
	}
	t.Logf("%d scripted calls read against the live schemas", checked)
}

func misfit(def model.ToolDef, tool string, args json.RawMessage) string {
	return parse.CheckArguments(def, args)
}

func TestTheExecutorsPressFitsTheToolItRunsThrough(t *testing.T) {
	defs := live(t)
	def, known := defs["browser_run_code_unsafe"]
	if !known {

		def = model.ToolDef{
			Name: "browser_run_code_unsafe",
			Parameters: json.RawMessage(`{"type":"object","additionalProperties":false,` +
				`"required":["code"],"properties":{"code":{"type":"string"}}}`),
		}
	}
	arguments, err := json.Marshal(map[string]any{
		"code": fmt.Sprintf(
			`async (page) => { await page.getByRole("button", { name: "Place order" }).click(); }`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if wrong := parse.CheckArguments(def, arguments); wrong != "" {
		t.Errorf("the executor's press does not fit the tool it runs through: %s", wrong)
	}
}

func TestAnOldShapedCallIsWrittenOutAsItWasAndWouldNotBeAcceptedNow(t *testing.T) {
	old := json.RawMessage(`{"element":"Continue with Email","ref":"f10e21"}`)
	def, known := live(t)[schema.LocatorClick]
	if !known {
		t.Fatalf("the hands are not offered under %q any more", schema.LocatorClick)
	}
	if wrong := parse.CheckArguments(def, old); wrong == "" {
		t.Error("the live schema accepts the shape the hands took before unit 16")
	}

	items := []model.Item{
		model.CallItem(model.FunctionCall{ID: "c1", Name: schema.LocatorClick, Arguments: old}),
		model.OutputItem("c1", "clicked"),
	}
	written := prompts.Transcript(items)
	if !strings.Contains(written, "f10e21") {
		t.Errorf("the transcript rewrote the call it was handed: %s", written)
	}
}

var _ = []mcp.Tool(browser.DefaultFakeTools)
