package store

import "strings"

func IsDocument(a Artifact) bool {
	step := ""
	if a.StepID != nil {
		step = *a.StepID
	}
	return isDocument(step, a.Kind, HasFile(a))
}

func isDocument(stepID string, kind ArtifactKind, file bool) bool {

	if kind == KindSource && !file {
		return true
	}
	if strings.TrimSpace(stepID) == "" || file {
		return false
	}
	switch kind {

	case KindQuestion, KindProposal, KindAction, KindHTML, KindDigest:
		return false
	}
	return true
}

func HasFile(a Artifact) bool {
	path, _ := a.Meta["path"].(string)
	return strings.TrimSpace(path) != ""
}

func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?, ", n), ", ")
}

func prefixed(columns, alias string) string {
	parts := strings.Split(columns, ", ")
	for i, part := range parts {
		parts[i] = alias + "." + part
	}
	return strings.Join(parts, ", ")
}
