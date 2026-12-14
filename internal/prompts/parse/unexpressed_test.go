package parse

import (
	"encoding/json"
	"strings"
	"testing"

	"errata-agent/internal/model"
)

const shapeNote = `"unexpressed":"a task that starts when another finishes has no field here"`

func TestANoteBesideATextReplyComesOutOfIt(t *testing.T) {
	const note = "there is no way to say this step is optional"
	reply := "<unexpressed>" + note + "</unexpressed>\nI read the page."
	said, rest := UnexpressedIn(reply)
	if said != note {
		t.Errorf("note = %q, want %q", said, note)
	}
	if strings.Contains(rest, "unexpressed") {
		t.Errorf("the element is still in the reply: %q", rest)
	}
	if strings.TrimSpace(rest) != "I read the page." {
		t.Errorf("the reply came back as %q", rest)
	}
}

func TestNoNoteIsTheOrdinaryCase(t *testing.T) {
	for _, args := range []string{`{"status":"done"}`, `{"unexpressed":null}`,
		`{"unexpressed":"   "}`, `not json`} {
		if note := Unexpressed(json.RawMessage(args)); note != "" {
			t.Errorf("%s gave the note %q", args, note)
		}
	}
	if note := Unexpressed(json.RawMessage(`{` + shapeNote + `}`)); note == "" {
		t.Error("a note that was written was not read")
	}
}

func TestNothingHasToPassUnexpressed(t *testing.T) {
	def := model.ToolDef{Name: "finish", Parameters: json.RawMessage(
		`{"type":"object","additionalProperties":false,` +
			`"required":["status","unexpressed"],` +
			`"properties":{"status":{"type":"string"},` +
			`"unexpressed":{"type":["string","null"]}}}`)}
	if wrong := CheckArguments(def, json.RawMessage(`{"status":"done"}`)); wrong != "" {
		t.Errorf("a call without the note was refused: %s", wrong)
	}
	if wrong := CheckArguments(def, json.RawMessage(`{}`)); wrong == "" {
		t.Error("a call missing a property that matters was allowed through")
	}
}
