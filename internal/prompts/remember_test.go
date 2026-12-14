package prompts

import (
	"strings"
	"testing"
)

func TestAnEmptyHeadWritesNothing(t *testing.T) {
	var empty strings.Builder
	WriteHead(&empty, Page{})
	if empty.String() != "" {
		t.Errorf("an empty block was written anyway: %q", empty.String())
	}
}
