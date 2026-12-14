package parse

import (
	"encoding/json"
	"strings"
)

const UnexpressedField = "unexpressed"

const UnexpressedChars = 1000

func Unexpressed(args json.RawMessage) string {
	var in struct {
		Unexpressed string `json:"unexpressed"`
	}
	if json.Unmarshal(args, &in) != nil {
		return ""
	}
	return clip(strings.TrimSpace(in.Unexpressed), UnexpressedChars)
}

func UnexpressedIn(text string) (string, string) {
	found, _ := scan(text, UnexpressedField)
	if len(found) == 0 {
		return "", text
	}
	notes := make([]string, 0, len(found))
	kept, at := strings.Builder{}, 0
	for _, element := range found {
		if note := strings.TrimSpace(element.body); note != "" {
			notes = append(notes, note)
		}
		kept.WriteString(text[at:element.start])
		at = element.end
	}
	kept.WriteString(text[at:])
	return clip(strings.Join(notes, " "), UnexpressedChars), kept.String()
}

const (
	ShapeReplan   = "replan"
	ShapeAnswer   = "answer"
	ShapeContinue = "continue"
	ShapeReply    = "reply"
)

func ShapeOf(text string) string {
	for _, shape := range []string{ShapeReplan, ShapeContinue, ShapeAnswer} {
		if found, _ := scan(text, shape); len(found) > 0 {
			return shape
		}
	}
	return ShapeReply
}
