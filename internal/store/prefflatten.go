package store

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	EventPreferencesFlattened = "preferences.flattened"

	EventPreferencesFlattenFailed = "preferences.flatten_failed"
)

const FlattenedMessage = "Preference files become prose"

const (
	FlattenedHeading = "What to do:"

	FlattenedNoticed = "What this agent noticed:"
)

const standingLinesHeading = "## What to do"

var standingLine = regexp.MustCompile(
	`^-\s*` + IDPattern("memory") + `\s*(?:\(([^)]*)\))?\s*:\s*(.*)$`)

func FlattenPreferenceFile(raw string) (string, bool) {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	mark := "\n" + standingLinesHeading + "\n"
	at := strings.LastIndex(raw, mark)
	if at < 0 {
		return raw, false
	}
	head, tail := raw[:at], raw[at+len(mark):]
	rules, noticed, found := []string{}, []string{}, false
	for _, line := range strings.Split(tail, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		match := standingLine.FindStringSubmatch(line)
		if match == nil {
			rules = append(rules, line)
			continue
		}
		found = true
		body := strings.Join(strings.Fields(match[2]), " ")
		if body == "" {
			continue
		}
		if ruleMark(match[1]) {
			rules = append(rules, "- "+body)
			continue
		}
		noticed = append(noticed, "- "+body)
	}
	if !found {
		return raw, false
	}
	out := strings.TrimRight(head, "\n") + "\n"
	if len(rules) > 0 {
		out += "\n" + FlattenedHeading + "\n" + strings.Join(rules, "\n") + "\n"
	}
	if len(noticed) > 0 {
		out += "\n" + FlattenedNoticed + "\n" + strings.Join(noticed, "\n") + "\n"
	}
	return out, true
}

func ruleMark(mark string) bool {
	for _, part := range strings.Split(mark, ",") {
		if strings.TrimSpace(part) == "rule" {
			return true
		}
	}
	return false
}

func (s *Store) flattenPreferences() {
	held, release := s.holdTree()
	defer release()
	if !held.treeOn() {
		return
	}
	files, _, err := held.ReadPreferenceFiles()
	if err != nil {
		return
	}
	type rewrite struct {
		file        PreferenceFile
		where       string
		before, raw string
	}
	plan := []rewrite{}
	for _, file := range files {
		where := filepath.Join(held.preferenceRoot(), filepath.FromSlash(file.Path))
		before, err := os.ReadFile(where)
		if err != nil {
			continue
		}
		after, changed := FlattenPreferenceFile(string(before))
		if !changed {
			continue
		}
		plan = append(plan, rewrite{file: file, where: where, before: string(before), raw: after})
	}
	if len(plan) == 0 {
		return
	}
	paths, record := []string{}, []map[string]any{}
	if err := held.Tx(func(tx *Store) error {
		for _, one := range plan {
			if err := writeAtomic(one.where, one.raw); err != nil {
				return err
			}
			before, where := one.before, one.where
			tx.onRollback(func() { _ = writeAtomic(where, before) })
			written := ParsePreferenceFile(one.raw)
			written.ID, written.Path, written.UpdatedAt = one.file.ID, one.file.Path, now()
			if err := tx.indexPreference(written); err != nil {
				return err
			}
			path := PreferencesDir + "/" + one.file.Path
			paths = append(paths, path)
			record = append(record, map[string]any{
				"id": one.file.ID, "path": path, "before": one.before, "after": one.raw,
			})
		}
		return tx.Append(EventPreferencesFlattened, EventIDs{}, map[string]any{
			"files": record,
		})
	}); err != nil {
		_ = held.Append(EventPreferencesFlattenFailed, EventIDs{}, map[string]any{
			"files": len(plan), "why": err.Error(),
		})
		return
	}
	held.commitNoting(FlattenedMessage, paths)
}
