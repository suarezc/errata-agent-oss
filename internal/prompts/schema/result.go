package schema

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
)

const (
	StatusOK = "ok"

	StatusPartial = "partial"

	StatusRefused = "refused"

	StatusNotFound = "not_found"

	StatusCut = "cut"

	StatusError = "error"
)

const (
	ReasonBadArguments = "bad_arguments"

	ReasonNothingGiven = "nothing_given"

	ReasonNotFound = "not_found"

	ReasonStoreError = "store_error"

	ReasonProviderError = "provider_error"

	ReasonBoxUnreachable = "box_unreachable"

	ReasonWebOffline = "web_offline"

	ReasonNotOnThisServer = "not_on_this_server"

	ReasonNoSuchWorker = "no_such_worker"

	ReasonEntryNotOpen = "entry_not_open"
)

func Answer(result any) string {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(result); err != nil {
		return `{"status":"error","detail":` + quote(err.Error()) + `}`
	}
	return strings.TrimRight(out.String(), "\n")
}

func OutputText(result any) string {
	kind := reflect.TypeOf(result)
	for kind != nil && kind.Kind() == reflect.Pointer {
		kind = kind.Elem()
	}
	if kind == nil || kind.Kind() != reflect.Struct {
		panic("a tool's result is a struct")
	}
	var b strings.Builder
	b.WriteString("OUTPUT. The answer is JSON. The fields are listed below, in " +
		"order. A field with no content is not present. A missing field means " +
		"there was nothing; it is not a fault.\n")
	writeOutput(&b, kind, "")
	return strings.TrimRight(b.String(), "\n")
}

func writeOutput(b *strings.Builder, kind reflect.Type, indent string) {
	for _, one := range fields(kind) {
		fmt.Fprintf(b, "%s%s (%s", indent, one.name, outputType(one))
		if len(one.enum) > 0 {
			fmt.Fprintf(b, ", one of: %s", strings.Join(one.enum, ", "))
		}
		b.WriteString(")")
		if one.desc != "" {
			b.WriteString(" — " + oneLine(one.desc))
		}
		b.WriteString("\n")
		if element := inside(one); element != nil {
			writeOutput(b, element, indent+"  ")
		}
	}
}

func inside(one property) reflect.Type {
	if one.kind == valuesType {
		return nil
	}
	element := one.kind
	if element.Kind() == reflect.Slice {
		element = element.Elem()
	}
	if element.Kind() == reflect.Struct {
		return element
	}
	return nil
}

func outputType(one property) string {
	if one.kind == valuesType {
		return "array"
	}
	switch one.kind.Kind() {
	case reflect.Slice:
		if one.kind.Elem().Kind() == reflect.Struct {
			return "array of objects"
		}
		return "array of " + scalarType(one.kind.Elem())
	case reflect.Struct:
		return "object"
	}
	return scalarType(one.kind)
}

func scalarType(kind reflect.Type) string {
	switch kind.Kind() {
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "boolean"
	case reflect.Int, reflect.Int64, reflect.Int32:
		return "integer"
	case reflect.Float64, reflect.Float32:
		return "number"
	}
	panic(fmt.Sprintf("no output type for %s", kind))
}
