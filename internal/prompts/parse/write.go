package parse

import (
	"encoding/json"
	"path"
	"strings"

	"errata-agent/internal/prompts/schema"
)

const (
	RuleWriteUnreadable = "write_unreadable"
	RulePathMissing     = "path_missing"
	RuleContentMissing  = "content_missing"
)

const ResultMalformed = "result_malformed"

type ResultFault = Fault

type Written struct {
	Path    string
	Content string
}

// FilePath is the path a task's file is kept under: slash-separated, relative,
// with no dot segment. An empty result means the path names no file.
func FilePath(raw string) string {
	cleaned := path.Clean("/" + strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/"))
	return strings.TrimPrefix(cleaned, "/")
}

func ParseWrite(args json.RawMessage) (*Written, *ResultFault) {
	var in schema.WriteArgs
	if err := json.Unmarshal(args, &in); err != nil {
		return nil, fault(ResultMalformed, RuleWriteUnreadable,
			"the arguments of %s are not the object its schema asks for: %s",
			schema.WriteTool, err)
	}
	out := &Written{Path: FilePath(in.Path), Content: in.Content}
	if out.Path == "" {
		return nil, fault(ResultMalformed, RulePathMissing, "%s names no path", schema.WriteTool)
	}
	if strings.TrimSpace(out.Content) == "" {
		return nil, fault(ResultMalformed, RuleContentMissing,
			"%s gives no content for %s", schema.WriteTool, out.Path)
	}
	return out, nil
}
