package model

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type capturedTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

func playwrightSchemas(t *testing.T) []capturedTool {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "playwright-tools.json"))
	if err != nil {
		t.Fatal(err)
	}
	var tools []capturedTool
	if err := json.Unmarshal(raw, &tools); err != nil {
		t.Fatal(err)
	}
	if len(tools) < 20 {
		t.Fatalf("the fixture has %d tools, which is not the Playwright server's list", len(tools))
	}
	return tools
}

func TestStrictifyMakesEveryPlaywrightSchemaStrict(t *testing.T) {
	for _, tool := range playwrightSchemas(t) {
		t.Run(tool.Name, func(t *testing.T) {
			strict := Strictify(tool.InputSchema)
			var node map[string]any
			if err := json.Unmarshal(strict, &node); err != nil {
				t.Fatal(err)
			}
			if node["$schema"] != nil {
				t.Error("the dialect marker survived")
			}
			checkStrict(t, node, tool.Name)

			again := Strictify(strict)
			if string(again) != string(strict) {
				t.Errorf("Strictify is not idempotent:\n%s\n---\n%s", strict, again)
			}
		})
	}
}

func checkStrict(t *testing.T, node map[string]any, where string) {
	t.Helper()
	properties, ok := node["properties"].(map[string]any)
	if ok {
		if node["additionalProperties"] != false {
			t.Errorf("%s: additionalProperties = %v", where, node["additionalProperties"])
		}
		required := map[string]bool{}
		for _, name := range stringList(node["required"]) {
			required[name] = true
		}
		for name, child := range properties {
			if !required[name] {
				t.Errorf("%s: %q is a property and is not required", where, name)
			}
			if object, ok := child.(map[string]any); ok {
				checkStrict(t, object, where+"."+name)
			}
		}
	}
	if items, ok := node["items"].(map[string]any); ok {
		checkStrict(t, items, where+"[]")
	}
}

func TestStrictifyMakesWhatWasOptionalNullable(t *testing.T) {
	strict := Strictify(json.RawMessage(`{
		"type":"object",
		"properties":{
			"target":{"type":"string"},
			"submit":{"type":"boolean"},
			"count":{"type":["integer"]}
		},
		"required":["target"]}`))
	var node struct {
		Required   []string `json:"required"`
		Properties map[string]struct {
			Type json.RawMessage `json:"type"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(strict, &node); err != nil {
		t.Fatal(err)
	}

	want := []string{"target", "count", "submit"}
	for i, name := range want {
		if i >= len(node.Required) || node.Required[i] != name {
			t.Fatalf("required = %v, want %v", node.Required, want)
		}
	}
	if got := string(node.Properties["target"].Type); got != `"string"` {
		t.Errorf("target's type = %s — it was required and should be untouched", got)
	}
	for _, name := range []string{"submit", "count"} {
		if got := string(node.Properties[name].Type); !json.Valid([]byte(got)) ||
			!contains(stringListOf(t, got), "null") {
			t.Errorf("%s's type = %s, and it was optional", name, got)
		}
	}
}

func TestStrictifyAnsweredForASchemaThatIsNotOne(t *testing.T) {
	for _, raw := range []string{"", "not json", "null", `{"type":"object"}`} {
		strict := Strictify(json.RawMessage(raw))
		var node map[string]any
		if err := json.Unmarshal(strict, &node); err != nil {
			t.Fatalf("%q became %s: %v", raw, strict, err)
		}
		if node["type"] != "object" || node["additionalProperties"] != false {
			t.Errorf("%q became %s", raw, strict)
		}
		if _, ok := node["properties"].(map[string]any); !ok {
			t.Errorf("%q became %s, which has no properties at all", raw, strict)
		}
	}
}

func stringListOf(t *testing.T, raw string) []string {
	t.Helper()
	var node any
	if err := json.Unmarshal([]byte(raw), &node); err != nil {
		return nil
	}
	if one, ok := node.(string); ok {
		return []string{one}
	}
	return stringList(node)
}

func contains(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

func TestStrictifyDropsWhatStrictModeForbids(t *testing.T) {
	forbidden := []string{"minLength", "maxLength", "pattern", "format", "minimum", "maximum",
		"multipleOf", "patternProperties", "unevaluatedProperties", "propertyNames", "minProperties",
		"maxProperties", "unevaluatedItems", "contains", "minContains", "maxContains", "minItems",
		"maxItems", "uniqueItems", "oneOf", "allOf", "not", "const", "$schema", "default"}
	for _, tool := range playwrightSchemas(t) {
		strict := string(Strictify(tool.InputSchema))
		for _, key := range forbidden {
			if strings.Contains(strict, `"`+key+`"`) {
				t.Errorf("%s: %q survived Strictify: %s", tool.Name, key, strict)
			}
		}
	}
	strict := string(Strictify(json.RawMessage(`{"type":"object","properties":{
		"data":{"type":"object","propertyNames":{"pattern":"^x"},"additionalProperties":{"type":"string"}},
		"mode":{"oneOf":[{"type":"string"},{"type":"null"}]}}}`)))
	if strings.Contains(strict, "propertyNames") || strings.Contains(strict, "oneOf") {
		t.Fatalf("forbidden keyword survived: %s", strict)
	}
	if !strings.Contains(strict, "anyOf") {
		t.Fatalf("oneOf was dropped instead of folded into anyOf: %s", strict)
	}
}
