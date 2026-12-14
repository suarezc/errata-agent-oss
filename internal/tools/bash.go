package tools

import (
	"context"
	"strings"

	"errata-agent/internal/boxes"
	"errata-agent/internal/execd"
	"errata-agent/internal/prompts/schema"
)

func (s *Set) BashCall(ctx context.Context, command string, timeoutSeconds int) string {
	return schema.Answer(s.BashAnswer(ctx, command, timeoutSeconds))
}

func (s *Set) BashAnswer(ctx context.Context, command string, timeoutSeconds int) schema.BashResult {
	if strings.TrimSpace(command) == "" {
		return schema.BashResult{Status: schema.StatusRefused, Reason: schema.ReasonNothingGiven}
	}
	if s.Shell == nil {
		return schema.BashResult{Status: schema.StatusRefused, Reason: schema.ReasonNotOnThisServer}
	}
	session, _, err := s.Shell(ctx)
	if err != nil {
		return schema.BashResult{Status: schema.StatusError,
			Reason: schema.ReasonBoxUnreachable, Detail: err.Error()}
	}
	s.copyMemory(ctx, session)
	if s.Bridge != nil {
		prefix, done := s.Bridge(ctx)
		defer done()
		command = prefix + command
	}
	result, err := session.Run(ctx, command, timeoutSeconds*1000)
	if err != nil {
		return schema.BashResult{Status: schema.StatusError,
			Reason: schema.ReasonBoxUnreachable, Detail: err.Error()}
	}
	return BashRan(result)
}

func BashRan(result boxes.Result) schema.BashResult {
	return schema.BashResult{
		Status:   schema.StatusOK,
		Exit:     result.Exit,
		Stdout:   strings.TrimRight(result.Stdout, "\n"),
		Stderr:   strings.TrimRight(result.Stderr, "\n"),
		TimedOut: result.Exit == execd.TimedOut,
		Cut:      result.Truncated,
	}
}
