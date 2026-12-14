package schema

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

var backticked = regexp.MustCompile("`([^`]+)`")

func propertyNames(raw json.RawMessage, into map[string]bool) {
	var node map[string]json.RawMessage
	if json.Unmarshal(raw, &node) != nil {
		return
	}
	if props, ok := node["properties"]; ok {
		var named map[string]json.RawMessage
		if json.Unmarshal(props, &named) == nil {
			for name, child := range named {
				into[name] = true
				propertyNames(child, into)
			}
		}
	}
	if items, ok := node["items"]; ok {
		propertyNames(items, into)
	}
	if enum, ok := node["enum"]; ok {
		var members []any
		if json.Unmarshal(enum, &members) == nil {
			for _, member := range members {
				if word, ok := member.(string); ok {
					into[word] = true
				}
			}
		}
	}
}

func arguments(d Def) []string {
	var shape struct {
		Required []string `json:"required"`
	}
	_ = json.Unmarshal(d.ToolDef().Parameters, &shape)
	return shape.Required
}

func TestSearchRecordsTextAndSchemaNameTheSameThings(t *testing.T) {
	d, known := Of(SearchRecord)
	if !known {
		t.Fatalf("%s is not in the one table", SearchRecord)
	}
	allowed := map[string]bool{}
	propertyNames(d.ToolDef().Parameters, allowed)
	if d.Result != nil {
		propertyNames(Shape(d.Result), allowed)
	}
	named := map[string]bool{}
	for _, found := range backticked.FindAllStringSubmatch(d.Text, -1) {
		named[found[1]] = true
	}
	for word := range named {
		if other, isTool := Of(word); isTool {
			propertyNames(other.ToolDef().Parameters, allowed)
			if other.Result != nil {
				propertyNames(Shape(other.Result), allowed)
			}
		}
	}
	for word := range named {
		if _, isTool := Of(word); isTool {
			continue
		}
		if !allowed[word] {
			t.Errorf("%s's Text names `%s`, which no schema it names holds", SearchRecord, word)
		}
	}
	for _, argument := range arguments(d) {
		if !named[argument] {
			t.Errorf("%s takes %q and its Text does not name it", SearchRecord, argument)
		}
	}
}

func TestSearchRecordTakesTheFusedShapeAndNothingOfTheFunnel(t *testing.T) {
	search, _ := Of(SearchRecord)
	takes := map[string]bool{}
	propertyNames(search.ToolDef().Parameters, takes)
	answers := map[string]bool{}
	propertyNames(Shape(search.Result), answers)
	for _, want := range []string{"query", "task", "scope", "since", "until", "work", "conversation"} {
		if !takes[want] {
			t.Errorf("search_record does not take %q", want)
		}
	}
	for _, want := range []string{"subjects", "at"} {
		if !answers[want] {
			t.Errorf("search_record does not answer %q", want)
		}
	}
	for _, gone := range []string{"within", "about_owner"} {
		if takes[gone] {
			t.Errorf("search_record still takes %q", gone)
		}
	}
	for _, gone := range []string{"order", "key", "newest", "weak"} {
		if answers[gone] {
			t.Errorf("search_record still answers %q", gone)
		}
	}
	if strings.Contains(search.Text, "locate_record") || strings.Contains(search.Text, "within") {
		t.Error("search_record's Text names the funnel")
	}
}

func TestSearchRecordIsOfferedOnEveryServerAndLocateRecordIsGone(t *testing.T) {
	for _, seat := range []Seat{Agent, Worker} {
		if !Seats(seat, SearchRecord) {
			t.Errorf("seat %d is not offered %s", seat, SearchRecord)
		}
	}
	if Seats(Writer, SearchRecord) {
		t.Errorf("the writer is offered %s", SearchRecord)
	}
	if _, known := Of("locate_record"); known {
		t.Error("locate_record is still in the one table")
	}
}

func TestEveryToolSearchRecordsTextNamesIsOfferedToTheSeat(t *testing.T) {
	for _, seat := range []Seat{Agent, Worker} {
		for _, def := range Seated(seat) {
			if def.Name != SearchRecord {
				continue
			}
			for _, found := range backticked.FindAllStringSubmatch(def.Description, -1) {
				if _, isTool := Of(found[1]); isTool && !Seats(seat, found[1]) {
					t.Errorf("seat %d's %s names `%s`, which the seat is not offered",
						seat, def.Name, found[1])
				}
			}
		}
	}
}
