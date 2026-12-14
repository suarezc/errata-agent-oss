package runner

import (
	"context"
	"strings"
	"time"

	"errata-agent/internal/prompts"
	"errata-agent/internal/store"
	"errata-agent/internal/tools"
)

func Known(s *store.Store, task store.Task) prompts.Known {
	known := prompts.Known{}
	if owner, err := s.GetOwner(); err == nil {
		known.Owner = owner
	}
	if standing, err := s.StandingWindow(store.StandingWindowSize); err == nil {
		known.Standing = standing
	}

	known.OnePager = OnePager(s)
	known.Accounts = accounts(s)
	if task.NotBefore != nil {
		known.Moment = *task.NotBefore
	}
	return known
}

func KnownAt(ctx context.Context, s *store.Store, task store.Task, step store.Step) prompts.Known {
	known := Known(s, task)
	known.Notes = NotesFor(s, task, step, nil)
	known.Memory, known.MemoryLeft = tools.MemoryFiles(ctx, s, MemoryQuery(task, step),
		tools.MemoryFilesHanded, tools.MemoryCharsHanded)
	if at, timed := Moment(task, step); timed {
		known.Moment = at.UTC().Format(time.RFC3339)
	}
	return known
}

func OnePager(s *store.Store) string {
	return index(s, store.KindOnePager, strings.TrimSpace)
}

func index(s *store.Store, kind string, clip func(string) string) string {
	document, err := s.Index(kind)
	if err != nil {
		return ""
	}
	return clip(document.Notes)
}

func Preferences(s *store.Store) []store.PreferenceFile {
	files, err := s.PreferenceFiles()
	if err != nil {
		return nil
	}
	return files
}

func accounts(s *store.Store) []store.Account {
	all, err := s.ListAccounts()
	if err != nil {
		return nil
	}
	owners := []store.Account{}
	for _, account := range all {
		if !store.IsIntegration(account.Name) {
			owners = append(owners, account)
		}
	}
	return owners
}

// MemoryQuery is what a step's memory is searched by: the task's goal, the
// step's title and its brief.
func MemoryQuery(task store.Task, step store.Step) string {
	return strings.Join([]string{task.Goal, step.Title, step.Brief}, "\n")
}
