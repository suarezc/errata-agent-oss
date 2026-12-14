package contract

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

var retired = []string{
	"own checkout window",
	"the worker is rebuilding it",
	"checkout had expired",
	"This page needs a browser",
	"Re-prepare the checkout from the start",

	"the element was found, visible and",
	"the page did not respond",
	"said nothing about why",
	"Dismiss it, or go another way",
	"read the page again",
	"take the address off the line you mean",
	"wait, then try again",
	"read the task's sources instead",
	"Carry on with the brief",
	"the prices are behind one",
	"accepted again for you",
	"landing.judged",
	"review.made",
}

func TestTheRetiredSentencesAreInNothingThatShips(t *testing.T) {
	fset := token.NewFileSet()
	err := filepath.WalkDir("..", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		slash := filepath.ToSlash(path)
		switch {
		case strings.HasSuffix(path, "_test.go"):

			return nil
		case strings.HasSuffix(path, ".go"):
			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return nil
			}
			ast.Inspect(file, func(node ast.Node) bool {
				lit, ok := node.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				said, err := strconv.Unquote(lit.Value)
				if err != nil {
					said = lit.Value
				}
				for _, gone := range retired {
					if strings.Contains(said, gone) {
						t.Errorf("%s:%d says %q, which this product retired",
							path, fset.Position(lit.Pos()).Line, gone)
					}
				}
				return true
			})
		case strings.HasPrefix(slash, "../prompts/") && strings.HasSuffix(path, ".md"):
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, gone := range retired {
				if strings.Contains(string(raw), gone) {
					t.Errorf("%s says %q, which this product retired", path, gone)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
