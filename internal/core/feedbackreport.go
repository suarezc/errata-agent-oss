package core

import (
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

const EventFeedbackFiled = store.EventFeedbackFiled

func (c *Core) fileFeedback(in schema.FeedbackArgs, ids store.EventIDs) schema.FeedbackResult {
	if in.Text == "" {
		return schema.FeedbackResult{Status: schema.StatusRefused, Reason: schema.ReasonBadArguments}
	}
	id, err := c.Store.AppendID(EventFeedbackFiled, ids, map[string]any{"text": in.Text})
	if err != nil {
		return schema.FeedbackResult{Status: schema.StatusError, Detail: err.Error()}
	}
	return schema.FeedbackResult{Status: schema.StatusOK, Report: store.FeedbackID(id)}
}
