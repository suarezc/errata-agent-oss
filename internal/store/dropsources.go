package store

import (
	"path/filepath"
	"strings"
)

const (
	EventSourcesDropped = "memory.sources_dropped"

	SourcesDroppedMessage = "Standing documents drop their sources list"
)

func DropSourcesLine(raw string) (string, bool) {
	rest, found := strings.CutPrefix(raw, "---\n")
	if !found {
		return raw, false
	}
	head, body, closed := strings.Cut(rest, "\n---\n")
	if !closed {
		return raw, false
	}
	kept, dropped := []string{}, false
	for _, line := range strings.Split(head, "\n") {
		if key, _, found := strings.Cut(line, ":"); found && strings.TrimSpace(key) == "sources" {
			dropped = true
			continue
		}
		kept = append(kept, line)
	}
	if !dropped {
		return raw, false
	}
	return "---\n" + strings.Join(kept, "\n") + "\n---\n" + body, true
}

func (s *Store) dropSources() {
	held, release := s.holdTree()
	defer release()
	if !held.treeOn() {
		return
	}
	files, err := held.scanTree()
	if err != nil {
		return
	}
	root, paths := held.memoryRoot(), []string{}
	for _, file := range files {
		after, changed := DropSourcesLine(strings.ReplaceAll(file.raw, "\r\n", "\n"))
		if !changed {
			continue
		}
		if err := writeAtomic(filepath.Join(root, filepath.FromSlash(file.path)), after); err != nil {
			continue
		}
		paths = append(paths, file.path)
	}
	if len(paths) == 0 {
		return
	}
	_ = held.Append(EventSourcesDropped, EventIDs{}, map[string]any{
		"files": len(paths), "paths": paths,
	})
	held.commitNoting(SourcesDroppedMessage, paths)
}
