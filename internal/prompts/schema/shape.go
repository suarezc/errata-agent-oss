package schema

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
)

type Tune func(*tuning)

type tuning struct {
	desc map[string]string
	enum map[string][]string
	drop map[string]bool
}

func Desc(path, text string) Tune {
	return func(t *tuning) { t.desc[path] = text }
}

func Omit(path string) Tune {
	return func(t *tuning) { t.drop[path] = true }
}

func Choices(path string, members ...string) Tune {
	return func(t *tuning) { t.enum[path] = members }
}

func Shape(params any, tune ...Tune) json.RawMessage {
	t := &tuning{
		desc: map[string]string{},
		enum: map[string][]string{},
		drop: map[string]bool{},
	}
	for _, one := range tune {
		one(t)
	}
	kind := reflect.TypeOf(params)
	for kind != nil && kind.Kind() == reflect.Pointer {
		kind = kind.Elem()
	}
	if kind == nil || kind.Kind() != reflect.Struct {
		panic("a tool's parameters are a struct")
	}
	return json.RawMessage(t.object(kind, "", nil, false))
}

type property struct {
	name     string
	kind     reflect.Type
	nullable bool
	desc     string
	enum     []string
}

func fields(kind reflect.Type) []property {
	out := []property{}
	for i := 0; i < kind.NumField(); i++ {
		field := kind.Field(i)
		if field.Anonymous && field.Type.Kind() == reflect.Struct {
			out = append(out, fields(field.Type)...)
			continue
		}
		name := field.Tag.Get("json")

		if name == "-" || name == "" || field.Tag.Get("schema") == "-" {
			continue
		}
		name, _, _ = strings.Cut(name, ",")
		one := property{name: name, kind: field.Type, desc: field.Tag.Get("desc")}
		if members := field.Tag.Get("enum"); members != "" {
			one.enum = strings.Split(members, "|")
		}
		if _, said := field.Tag.Lookup("null"); said {
			one.nullable = true
		}
		if one.kind.Kind() == reflect.Pointer {
			one.nullable, one.kind = true, one.kind.Elem()
		}
		out = append(out, one)
	}
	return out
}

func (t *tuning) object(kind reflect.Type, path string, at *property, nullable bool) string {
	found := fields(kind)
	names := make([]string, 0, len(found))
	written := make([]string, 0, len(found))
	for _, one := range found {
		where := under(path, one.name)
		if t.drop[where] {
			continue
		}
		names = append(names, quote(one.name))
		written = append(written, quote(one.name)+":"+t.property(one, where))
	}
	var b strings.Builder
	b.WriteString(`{"type":`)
	if nullable {
		b.WriteString(`["object","null"]`)
	} else {
		b.WriteString(`"object"`)
	}
	b.WriteString(`,"additionalProperties":false,"required":[`)
	b.WriteString(strings.Join(names, ","))
	b.WriteString(`]`)
	if at != nil && at.desc != "" {
		b.WriteString(`,"description":` + quote(at.desc))
	}
	b.WriteString(`,"properties":{` + strings.Join(written, ",") + `}}`)
	return b.String()
}

func (t *tuning) property(one property, path string) string {
	if text, replaced := t.desc[path]; replaced {
		one.desc = text
	}
	if members, replaced := t.enum[path]; replaced {
		one.enum = members
	}

	if one.kind == valuesType {
		return t.object(reflect.TypeOf(struct{}{}), path, &one, one.nullable)
	}
	switch one.kind.Kind() {
	case reflect.Struct:
		return t.object(one.kind, path, &one, one.nullable)
	case reflect.Slice:
		return t.list(one, path)
	}
	var b strings.Builder
	b.WriteString(`{"type":` + jsonType(one.kind, one.nullable))
	if len(one.enum) > 0 {
		members := make([]string, 0, len(one.enum)+1)
		for _, member := range one.enum {
			members = append(members, quote(member))
		}
		if one.nullable {
			members = append(members, "null")
		}
		b.WriteString(`,"enum":[` + strings.Join(members, ",") + `]`)
	}
	if one.desc != "" {
		b.WriteString(`,"description":` + quote(one.desc))
	}
	b.WriteString("}")
	return b.String()
}

func (t *tuning) list(one property, path string) string {
	element := one.kind.Elem()
	items := ""
	switch element.Kind() {
	case reflect.Struct:
		items = t.object(element, path, nil, false)
	default:
		items = `{"type":` + jsonType(element, false)
		if len(one.enum) > 0 {
			members := make([]string, 0, len(one.enum))
			for _, member := range one.enum {
				members = append(members, quote(member))
			}
			items += `,"enum":[` + strings.Join(members, ",") + `]`
		}
		items += `}`
	}
	kind := `"array"`
	if one.nullable {
		kind = `["array","null"]`
	}
	out := `{"type":` + kind
	if one.desc != "" {
		out += `,"description":` + quote(one.desc)
	}
	return out + `,"items":` + items + `}`
}

func jsonType(kind reflect.Type, nullable bool) string {
	name := ""
	switch kind.Kind() {
	case reflect.String:
		name = "string"
	case reflect.Bool:
		name = "boolean"
	case reflect.Int, reflect.Int64, reflect.Int32:
		name = "integer"
	case reflect.Float64, reflect.Float32:
		name = "number"
	case reflect.Slice:
		name = "array"
	case reflect.Struct:
		name = "object"
	default:
		panic(fmt.Sprintf("no JSON type for %s", kind))
	}
	if nullable {
		return `["` + name + `","null"]`
	}
	return `"` + name + `"`
}

func under(path, name string) string {
	if path == "" {
		return name
	}
	return path + "." + name
}

func quote(text string) string {
	encoded, err := json.Marshal(text)
	if err != nil {
		panic("a description is not a string: " + err.Error())
	}
	return string(encoded)
}

func Properties(params any) []string {
	kind := reflect.TypeOf(params)
	for kind != nil && kind.Kind() == reflect.Pointer {
		kind = kind.Elem()
	}
	out := []string{}
	for _, one := range fields(kind) {
		out = append(out, one.name)
	}
	return out
}

type Values json.RawMessage

var valuesType = reflect.TypeOf(Values(nil))

func (v *Values) UnmarshalJSON(raw []byte) error {
	*v = append((*v)[:0], raw...)
	return nil
}

func (v Values) MarshalJSON() ([]byte, error) {
	if len(v) == 0 {
		return []byte("null"), nil
	}
	return v, nil
}
