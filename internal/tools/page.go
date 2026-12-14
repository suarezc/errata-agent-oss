package tools

import (
	"time"

	"errata-agent/internal/owner"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/session"
	"errata-agent/internal/store"
)

func RevokeSessionCall(db *store.Store) schema.RevokeResult {
	if db == nil {
		return schema.RevokeResult{Status: schema.StatusRefused,
			Reason: schema.ReasonNotOnThisServer}
	}
	if _, err := session.Revoke(db); err != nil {
		return schema.RevokeResult{Status: schema.StatusError,
			Reason: schema.ReasonStoreError, Detail: err.Error()}
	}
	_ = db.Append(session.EventRevoked, store.EventIDs{}, map[string]any{"via": ViaLoop})
	return schema.RevokeResult{Status: schema.StatusOK}
}

const ViaLoop = "loop"

func LoginCodeCall(db *store.Store) schema.LoginCodeResult {
	if db == nil {
		return schema.LoginCodeResult{Status: schema.StatusRefused,
			Reason: schema.ReasonNotOnThisServer}
	}
	page := owner.URL(db)
	if page == "" {
		return schema.LoginCodeResult{Status: schema.StatusRefused,
			Reason: schema.ReasonNotOnThisServer}
	}
	code, _, err := owner.MintCode(db)
	if err != nil {
		return schema.LoginCodeResult{Status: schema.StatusError,
			Reason: schema.ReasonStoreError, Detail: err.Error()}
	}
	return schema.LoginCodeResult{Status: schema.StatusOK, Code: code, Page: page,
		Minutes: int(owner.CodeWindow / time.Minute)}
}
