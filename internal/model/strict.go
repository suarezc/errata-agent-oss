package model

import "encoding/json"

func Strictify(schema json.RawMessage) json.RawMessage {
	var node any
	if len(schema) == 0 || json.Unmarshal(schema, &node) != nil {
		node = map[string]any{}
	}
	if _, ok := node.(map[string]any); !ok {
		node = map[string]any{}
	}
	strict := strictify(node, true)
	out, err := json.Marshal(strict)
	if err != nil {
		return json.RawMessage(`{"type":"object","properties":{},"required":[],` +
			`"additionalProperties":false}`)
	}
	return out
}

func strictify(node any, root bool) any {
	object, ok := node.(map[string]any)
	if !ok {
		if list, ok := node.([]any); ok {
			out := make([]any, 0, len(list))
			for _, item := range list {
				out = append(out, strictify(item, false))
			}
			return out
		}
		return node
	}

	out := map[string]any{}
	for key, value := range object {
		if !strictKeywords[key] {

			switch key {
			case "oneOf":
				out["anyOf"] = strictify(value, false)
			case "const":
				out["enum"] = []any{value}
			}
			continue
		}
		switch key {
		case "properties", "$defs", "definitions":
			out[key] = strictifyMap(value)
		case "items", "additionalItems", "contains", "if", "then", "else", "not":
			out[key] = strictify(value, false)
		case "anyOf", "oneOf", "allOf", "prefixItems":
			out[key] = strictify(value, false)
		default:
			out[key] = value
		}
	}

	properties, hasProperties := out["properties"].(map[string]any)
	if root && !hasProperties {
		properties, hasProperties = map[string]any{}, true
		out["properties"] = properties
	}
	if !hasProperties && !isObjectType(out["type"]) {
		return out
	}
	if root {
		out["type"] = "object"
	}
	out["additionalProperties"] = false

	was := map[string]bool{}
	required := make([]string, 0, len(properties))
	for _, name := range stringList(out["required"]) {
		if _, ok := properties[name]; !ok || was[name] {
			continue
		}
		was[name] = true
		required = append(required, name)
	}
	added := make([]string, 0, len(properties))
	for name := range properties {
		if was[name] {
			continue
		}
		added = append(added, name)
		properties[name] = nullable(properties[name])
	}
	sortStrings(added)
	out["required"] = append(required, added...)
	return out
}

var strictKeywords = map[string]bool{
	"type": true, "properties": true, "required": true, "additionalProperties": true,
	"items": true, "enum": true, "anyOf": true, "$ref": true, "$defs": true,
	"definitions": true, "description": true, "title": true,
}

func strictifyMap(value any) any {
	object, ok := value.(map[string]any)
	if !ok {
		return value
	}
	out := map[string]any{}
	for name, child := range object {
		out[name] = strictify(child, false)
	}
	return out
}

func nullable(value any) any {
	object, ok := value.(map[string]any)
	if !ok {
		return value
	}
	switch declared := object["type"].(type) {
	case string:
		if declared == "null" {
			return object
		}
		object["type"] = []any{declared, "null"}
	case []any:
		for _, one := range declared {
			if one == "null" {
				return object
			}
		}
		object["type"] = append(declared, "null")
	default:

		if branches, ok := object["anyOf"].([]any); ok {
			for _, branch := range branches {
				if child, ok := branch.(map[string]any); ok && child["type"] == "null" {
					return object
				}
			}
			object["anyOf"] = append(branches, map[string]any{"type": "null"})
		}
	}
	return object
}

func isObjectType(value any) bool {
	switch declared := value.(type) {
	case string:
		return declared == "object"
	case []any:
		for _, one := range declared {
			if one == "object" {
				return true
			}
		}
	}
	return false
}

func stringList(value any) []string {
	list, ok := value.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		if text, ok := item.(string); ok {
			out = append(out, text)
		}
	}
	return out
}

func sortStrings(list []string) {
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && list[j] < list[j-1]; j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
}
