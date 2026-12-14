package schema

import (
	"encoding/json"
	"testing"

	"errata-agent/internal/model"
)

func TestEverySchemaIsAlreadyStrict(t *testing.T) {
	every := Every()
	every = append(every, LocatorDefs()...)
	every = append(every, LookDef(), WriteDef(), PrintDef())
	if len(every) < 30 {
		t.Fatalf("the table is %d tools, which is not all of them", len(every))
	}
	for _, def := range every {
		want := plain(t, string(def.Parameters))
		got := plain(t, string(model.Strictify(def.Parameters)))
		if got != want {
			t.Errorf("Strictify changed the %s schema:\n%s\n---\n%s", def.Name, want, got)
		}
	}
}

func plain(t *testing.T, raw string) string {
	t.Helper()
	var node any
	if err := json.Unmarshal([]byte(raw), &node); err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(node)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}
