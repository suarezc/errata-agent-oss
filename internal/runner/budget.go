package runner

import (
	"fmt"

	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

const RuleTokenCap = "token_cap"

func TokensSpent(s *store.Store, taskID string) int64 {
	total, err := s.TaskTokens(taskID)
	if err != nil {
		return 0
	}
	return total + tokensIn(s, turnlog.TaskPath(taskID))
}

func tokensIn(s *store.Store, path string) int64 {
	if path == "" {
		return 0
	}
	turns, err := turnlog.Read(s.DataDir(), path)
	if err != nil {
		return 0
	}
	return store.UsageOfTurns(turns).Tokens()
}

func OverTokenCap(s *store.Store, task store.Task) (string, bool) {
	cap := task.Constraints.TokenCap
	if cap <= 0 {
		return "", false
	}
	spent := TokensSpent(s, task.ID)
	if spent < cap {
		return "", false
	}
	return fmt.Sprintf("the task has spent %d tokens of its %d-token ceiling",
		spent, cap), true
}
