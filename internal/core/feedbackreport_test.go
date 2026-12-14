package core

import (
	"path/filepath"
	"testing"

	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

func TestAFiledReportIsRecordedAndReadBackReadOnly(t *testing.T) {
	c := loop(t)
	if got := c.fileFeedback(schema.FeedbackArgs{}, store.EventIDs{}); got.Status != schema.StatusRefused {
		t.Fatalf("an empty report filed: %+v", got)
	}
	got := c.fileFeedback(schema.FeedbackArgs{Text: "browser_file_upload refused the box path"},
		store.EventIDs{})
	if got.Status != schema.StatusOK || got.Report == "" {
		t.Fatalf("the report was not filed: %+v", got)
	}
	reports, err := store.ReadFeedback(filepath.Join(c.Store.DataDir(), store.DBFile), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(reports) != 1 || reports[0].ID != got.Report ||
		reports[0].Text != "browser_file_upload refused the box path" {
		t.Fatalf("reports = %+v", reports)
	}
}
