package contract

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
)

var memberOrder = map[string]int{
	"type": 0, "enum": 1, "additionalProperties": 2, "required": 3,
	"description": 4, "items": 5, "properties": 6,
}

func canonical(raw []byte) (string, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	value, err := readValue(dec)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	writeValue(&b, value, "", false)
	return b.String(), nil
}

type member struct {
	name  string
	value any
}

type ordered []member

func readValue(dec *json.Decoder) (any, error) {
	token, err := dec.Token()
	if err != nil {
		return nil, err
	}
	return readFrom(dec, token)
}

func readFrom(dec *json.Decoder, token json.Token) (any, error) {
	delim, isDelim := token.(json.Delim)
	if !isDelim {
		return token, nil
	}
	switch delim {
	case '{':
		out := ordered{}
		for {
			key, err := dec.Token()
			if err != nil {
				return nil, err
			}
			if end, ok := key.(json.Delim); ok && end == '}' {
				return out, nil
			}
			value, err := readValue(dec)
			if err != nil {
				return nil, err
			}
			out = append(out, member{name: key.(string), value: value})
		}
	case '[':
		out := []any{}
		for {
			token, err := dec.Token()
			if err != nil {
				return nil, err
			}
			if end, ok := token.(json.Delim); ok && end == ']' {
				return out, nil
			}
			value, err := readFrom(dec, token)
			if err != nil {
				return nil, err
			}
			out = append(out, value)
		}
	}
	return nil, io.ErrUnexpectedEOF
}

func writeValue(b *strings.Builder, value any, indent string, bag bool) {
	switch v := value.(type) {
	case ordered:
		writeObject(b, v, indent, bag)
	case []any:
		if len(v) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteString("[\n")
		for i, item := range v {
			b.WriteString(indent + "  ")
			writeValue(b, item, indent+"  ", false)
			if i < len(v)-1 {
				b.WriteString(",")
			}
			b.WriteString("\n")
		}
		b.WriteString(indent + "]")
	case nil:
		b.WriteString("null")
	default:
		encoded, _ := json.Marshal(v)
		b.Write(encoded)
	}
}

func writeObject(b *strings.Builder, object ordered, indent string, bag bool) {
	if len(object) == 0 {
		b.WriteString("{}")
		return
	}
	members := append(ordered{}, object...)
	if !bag {
		sort.SliceStable(members, func(i, j int) bool {
			return rank(members[i].name) < rank(members[j].name)
		})
	}
	b.WriteString("{\n")
	for i, m := range members {
		fmt.Fprintf(b, "%s  %q: ", indent, m.name)

		if !bag && m.name == "required" {
			m.value = sorted(m.value)
		}
		writeValue(b, m.value, indent+"  ", !bag && m.name == "properties")
		if i < len(members)-1 {
			b.WriteString(",")
		}
		b.WriteString("\n")
	}
	b.WriteString(indent + "}")
}

func rank(name string) int {
	if n, known := memberOrder[name]; known {
		return n
	}
	return len(memberOrder) + 1
}

func sorted(value any) any {
	list, ok := value.([]any)
	if !ok {
		return value
	}
	out := append([]any{}, list...)
	sort.SliceStable(out, func(i, j int) bool {
		left, leftOK := out[i].(string)
		right, rightOK := out[j].(string)
		return leftOK && rightOK && left < right
	})
	return out
}
