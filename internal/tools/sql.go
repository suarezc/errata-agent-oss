package tools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

func SQLCall(ctx context.Context, db *store.Store, query string) string {
	return schema.Answer(SQLAnswer(ctx, db, query))
}

func SQLAnswer(ctx context.Context, db *store.Store, query string) schema.SQLResult {
	if db == nil {
		return schema.SQLResult{Status: schema.StatusRefused, Reason: reasonNoRecord}
	}
	if strings.TrimSpace(query) == "" {
		return schema.SQLResult{Status: schema.StatusRefused, Reason: schema.ReasonNothingGiven}
	}
	answer, err := db.ReadOnlySQL(ctx, query)
	if err != nil {
		return schema.SQLResult{Status: schema.StatusError, Detail: err.Error()}
	}
	return sqlRows(answer)
}

const reasonNoRecord = "no_record"

func sqlRows(answer *store.SQLAnswer) schema.SQLResult {
	if answer == nil || len(answer.Rows) == 0 {
		return schema.SQLResult{Status: schema.StatusOK}
	}
	body, binary := rowsAsJSON(jsonKeys(answer.Columns), answer.Rows)
	out := schema.SQLResult{
		Status: schema.StatusOK, Rows: len(answer.Rows), Binary: binary,
		Data: schema.Values(body),
	}
	if answer.Cut > 0 {
		out.Status, out.More, out.AtLeast = schema.StatusCut, answer.Cut, answer.CutAtLeast
	}
	return out
}

func jsonKeys(columns []string) []string {
	seen := map[string]int{}
	keys := make([]string, 0, len(columns))
	for _, column := range columns {
		seen[column]++
		if n := seen[column]; n > 1 {
			column = fmt.Sprintf("%s:%d", column, n)
		}
		keys = append(keys, column)
	}
	return keys
}

func rowsAsJSON(keys []string, rows [][]any) (string, bool) {
	binary := false
	var b strings.Builder
	b.WriteString("[\n")
	for i, row := range rows {
		b.WriteString("{")
		for j, key := range keys {
			if j > 0 {
				b.WriteString(",")
			}
			var value any
			if j < len(row) {
				value = row[j]
			}
			if raw, is := value.([]byte); is {
				value = base64.StdEncoding.EncodeToString(raw)
				binary = true
			}
			b.Write(mustJSON(key))
			b.WriteString(":")
			b.Write(mustJSON(value))
		}
		b.WriteString("}")
		if i < len(rows)-1 {
			b.WriteString(",")
		}
		b.WriteString("\n")
	}
	b.WriteString("]")
	return b.String(), binary
}

func mustJSON(value any) []byte {
	out, err := json.Marshal(value)
	if err != nil {
		return []byte(fmt.Sprintf("%q", fmt.Sprint(value)))
	}
	return out
}
