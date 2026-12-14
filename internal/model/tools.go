package model

import (
	"encoding/json"
	"strings"
)

type ToolDef struct {
	Name        string
	Description string
	Parameters  json.RawMessage
}

type FunctionCall struct {
	ID        string
	Name      string
	Arguments json.RawMessage
}

func (c FunctionCall) String() string {
	args := strings.TrimSpace(string(c.Arguments))
	if args == "" {
		args = "{}"
	}

	var probe map[string]any
	if err := json.Unmarshal([]byte(args), &probe); err == nil {
		if encoded, err := json.Marshal(probe); err == nil {
			args = string(encoded)
		}
	}
	return c.Name + " " + args
}

type FunctionOutput struct {
	CallID string
	Output string
}

const (
	RoleUser      = "user"
	RoleAssistant = "assistant"
)

type Item struct {
	Role string
	Text string

	ImageBase64 string
	ImageMIME   string

	Screenshot string

	Call       *FunctionCall
	CallOutput *FunctionOutput

	Opaque json.RawMessage `json:",omitempty"`

	At string

	Recorded string
}

func (i Item) Recording(recorded string) Item {
	i.Recorded = recorded
	return i
}

func UserItem(text string) Item { return Item{Role: RoleUser, Text: text} }

func (i Item) Arrived(at string) Item {
	i.At = at
	return i
}

func AssistantItem(text string) Item { return Item{Role: RoleAssistant, Text: text} }

func ImageItem(text, imageBase64, mime, path string) Item {
	return Item{Role: RoleUser, Text: text, ImageBase64: imageBase64,
		ImageMIME: mime, Screenshot: path}
}

func CallItem(call FunctionCall) Item { return Item{Call: &call} }

func OutputItem(callID, output string) Item {
	return Item{CallOutput: &FunctionOutput{CallID: callID, Output: output}}
}

const (
	ToolChoiceAuto     = "auto"
	ToolChoiceRequired = "required"
)

func (in ModelInput) Conversation() []Item {
	if len(in.Items) > 0 {
		return in.Items
	}
	return []Item{{Role: RoleUser, Text: in.User,
		ImageBase64: in.ImageBase64, ImageMIME: in.ImageMIME}}
}

func (in ModelInput) HasCalls() bool {
	for _, item := range in.Items {
		if item.Call != nil || item.CallOutput != nil || len(item.Opaque) > 0 {
			return true
		}
	}
	return false
}

func (in ModelInput) FlatText() string {
	if len(in.Items) == 0 {
		return in.User
	}
	var b strings.Builder
	for _, item := range in.Items {
		if strings.TrimSpace(item.Text) == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(item.Text)
	}
	return b.String()
}

func (in ModelInput) FirstImage() (string, string) {
	if in.ImageBase64 != "" {
		return in.ImageBase64, in.ImageMIME
	}
	for _, item := range in.Items {
		if item.ImageBase64 != "" {
			return item.ImageBase64, item.ImageMIME
		}
	}
	return "", ""
}
