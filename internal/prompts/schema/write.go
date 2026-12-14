package schema

import (
	"encoding/json"
	"strings"

	"errata-agent/internal/model"
)

const (
	WriteTool = "write"

	PrintTool = "print"
)

type WriteArgs struct {
	Path    string `json:"path" desc:"The file's path, such as rooms.html. Writing a path again replaces the file at that path."`
	Content string `json:"content" desc:"The whole text of the file."`
}

var Write = Def{
	Name: WriteTool,
	Text: "Put a file on disk at `path`, holding `content`. The answer gives the " +
		"file's artifact id.",
	Args:   WriteArgs{},
	Result: WriteResult{},
	Seats:  Agent | Worker,
	Flags:  OwnWriting,
}

type WriteResult struct {
	Status   string `json:"status" enum:"ok|refused|error" desc:"ok: the file is on disk. refused: the call gave no path or no content, and nothing was written. error: the file could not be kept."`
	Reason   string `json:"reason,omitempty" enum:"bad_arguments|store_error" desc:"The cause of the refusal or the failure."`
	Rule     string `json:"rule,omitempty" desc:"The field that failed."`
	Artifact string `json:"artifact,omitempty" desc:"The file's artifact id."`
	Path     string `json:"path,omitempty" desc:"The path the file is at."`
	Bytes    int    `json:"bytes,omitempty" desc:"The size of the file in bytes."`
	Detail   string `json:"detail,omitempty" desc:"The exact error text."`
}

type PrintArgs struct {
	Path string `json:"path" desc:"The path of an html file written with write."`
}

var Print = Def{
	Name: PrintTool,
	Text: "Print an html file written with `write` to PDF. The answer gives the PDF's " +
		"artifact id, or why the PDF was not made.",
	Args:   PrintArgs{},
	Result: PrintResult{},
	Seats:  Agent | Worker,
	Flags:  OwnWriting,
}

type PrintResult struct {
	Status   string `json:"status" enum:"ok|refused|error" desc:"ok: the PDF is made. refused: no html file was written at that path. error: the PDF was not made."`
	Reason   string `json:"reason,omitempty" enum:"nothing_given|not_written|not_html|print_failed" desc:"nothing_given: the call gave no path. not_written: no file was written at that path. not_html: the file at that path is not html. print_failed: the browser did not print the page."`
	Artifact string `json:"artifact,omitempty" desc:"The PDF's artifact id."`
	Pages    int    `json:"pages,omitempty" desc:"The number of pages in the PDF."`
	Bytes    int    `json:"bytes,omitempty" desc:"The size of the PDF in bytes."`
	Detail   string `json:"detail,omitempty" desc:"The exact error text."`
}

func WriteDef() model.ToolDef { return Write.ToolDef() }

func PrintDef() model.ToolDef { return Print.ToolDef() }

func PrintCall(args json.RawMessage) PrintArgs {
	var in PrintArgs
	_ = json.Unmarshal(args, &in)
	return PrintArgs{Path: strings.TrimSpace(in.Path)}
}
