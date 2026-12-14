package parse

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"errata-agent/internal/model"
)

func CheckArguments(def model.ToolDef, arguments json.RawMessage) string {
	return CheckAgainst(def.Name, def.Parameters, arguments)
}

func CheckAgainst(what string, parameters, arguments json.RawMessage) string {
	var shape struct {
		Required             []string                   `json:"required"`
		Properties           map[string]json.RawMessage `json:"properties"`
		AdditionalProperties *bool                      `json:"additionalProperties"`
	}
	if len(parameters) == 0 || json.Unmarshal(parameters, &shape) != nil {
		return ""
	}
	var given map[string]json.RawMessage
	if len(arguments) == 0 {
		given = map[string]json.RawMessage{}
	} else if json.Unmarshal(arguments, &given) != nil {
		return "the arguments are not a JSON object"
	}
	missing := []string{}
	for _, name := range shape.Required {

		if name == UnexpressedField {
			continue
		}
		if _, found := given[name]; !found {
			missing = append(missing, name)
		}
	}
	unknown := []string{}
	closed := shape.AdditionalProperties != nil && !*shape.AdditionalProperties
	if closed && len(shape.Properties) > 0 {
		for name := range given {
			if _, allowed := shape.Properties[name]; !allowed {
				unknown = append(unknown, name)
			}
		}
	}
	sort.Strings(unknown)
	switch {
	case len(missing) > 0 && len(unknown) > 0:
		return fmt.Sprintf("%s takes %s and this call leaves out %s and passes %s, "+
			"which it does not take", what, properties(shape.Properties),
			strings.Join(missing, ", "), strings.Join(unknown, ", "))
	case len(missing) > 0:
		return fmt.Sprintf("%s takes %s and this call leaves out %s",
			what, properties(shape.Properties), strings.Join(missing, ", "))
	case len(unknown) > 0:
		return fmt.Sprintf("%s takes %s and this call passes %s, which it does not take",
			what, properties(shape.Properties), strings.Join(unknown, ", "))
	}

	for name, property := range shape.Properties {
		value, found := given[name]
		if !found || len(value) == 0 || string(value) == "null" {
			continue
		}
		if !object(value) {
			continue
		}
		if wrong := CheckAgainst(what+"."+name, property, value); wrong != "" {
			return wrong
		}
	}
	return ""
}

func object(raw json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(raw))
	return strings.HasPrefix(trimmed, "{")
}

func properties(shape map[string]json.RawMessage) string {
	names := make([]string, 0, len(shape))
	for name := range shape {
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) == 0 {
		return "no arguments"
	}
	return strings.Join(names, ", ")
}
