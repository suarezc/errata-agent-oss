package runner

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"errata-agent/internal/browser"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts/parse"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

// MetaWritten is the path a file was written at with write. print finds the file
// by it, among the files of the same task.
const MetaWritten = "written"

func (i *instruments) write(call model.FunctionCall) (toolOutput, []model.Item, *stepFailure) {
	started := time.Now()
	answer := func(out schema.WriteResult) (toolOutput, []model.Item, *stepFailure) {
		text := schema.Answer(out)
		i.caller.Tool(i.eventIDs, call.Name, argumentsOf(call), text, time.Since(started))
		return toolOutput{Output: text}, nil, nil
	}
	in, faulted := parse.ParseWrite(call.Arguments)
	if faulted != nil {
		i.caller.Failed(i.eventIDs, ModelSeat(i.seat), faulted, string(call.Arguments))
		return answer(schema.WriteResult{Status: schema.StatusRefused,
			Reason: schema.ReasonBadArguments, Rule: faulted.Rule, Detail: faulted.Detail})
	}
	content := i.runner.scrub(i.step.ID, in.Content)
	file, err := i.runner.keepOnRecord(i.task, i.step, newFile{
		Name: path.Base(in.Path), Body: content, Data: []byte(content), Via: "write",
		Meta: map[string]any{MetaWritten: in.Path},
	})
	if err != nil {
		return answer(schema.WriteResult{Status: schema.StatusError,
			Reason: schema.ReasonStoreError, Path: in.Path, Detail: err.Error()})
	}
	return answer(schema.WriteResult{Status: schema.StatusOK, Artifact: file.ID,
		Path: in.Path, Bytes: len(content)})
}

const (
	PrintNotWritten = "not_written"
	PrintNotHTML    = "not_html"
	PrintFailed     = "print_failed"
)

func (i *instruments) print(ctx context.Context, call model.FunctionCall) (toolOutput, []model.Item, *stepFailure) {
	started := time.Now()
	answer := func(out schema.PrintResult) (toolOutput, []model.Item, *stepFailure) {
		text := schema.Answer(out)
		i.caller.Tool(i.eventIDs, call.Name, argumentsOf(call), text, time.Since(started))
		return toolOutput{Output: text}, nil, nil
	}
	where := parse.FilePath(schema.PrintCall(call.Arguments).Path)
	if where == "" {
		return answer(schema.PrintResult{Status: schema.StatusRefused,
			Reason: schema.ReasonNothingGiven})
	}
	page, found := i.runner.written(i.task.ID, where)
	if !found {
		return answer(schema.PrintResult{Status: schema.StatusRefused, Reason: PrintNotWritten})
	}
	if kind, _ := page.Meta["contentType"].(string); !strings.HasPrefix(kind, "text/html") {
		return answer(schema.PrintResult{Status: schema.StatusRefused, Reason: PrintNotHTML,
			Detail: "the file at " + where + " is " + kind})
	}
	rel, _ := page.Meta["path"].(string)
	html, err := os.ReadFile(filepath.Join(i.runner.Store.DataDir(), filepath.Clean("/"+rel)))
	if err != nil {
		return answer(schema.PrintResult{Status: schema.StatusError, Reason: PrintFailed,
			Detail: err.Error()})
	}
	var on browser.Session
	if i.browser != nil {
		on = i.browser.session
	}
	pdf, err := i.runner.printPage(ctx, i.task, i.step, page, string(html), on)
	if err != nil {
		return answer(schema.PrintResult{Status: schema.StatusError, Reason: PrintFailed,
			Detail: err.Error()})
	}
	return answer(schema.PrintResult{Status: schema.StatusOK, Artifact: pdf.ID,
		Pages: metaCount(pdf.Meta["pages"]), Bytes: metaCount(pdf.Meta["bytes"])})
}

// written is the newest file this task wrote at the path.
func (r *Runner) written(taskID, where string) (store.Artifact, bool) {
	artifacts, err := r.Store.ListArtifacts(taskID)
	if err != nil {
		return store.Artifact{}, false
	}
	for n := len(artifacts) - 1; n >= 0; n-- {
		if at, _ := artifacts[n].Meta[MetaWritten].(string); at == where {
			return artifacts[n], true
		}
	}
	return store.Artifact{}, false
}

func metaCount(value any) int {
	switch n := value.(type) {
	case int:
		return n
	case float64:
		return int(n)
	}
	return 0
}
