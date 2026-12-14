package core

import (
	"fmt"
	"strings"
	"time"

	"errata-agent/internal/store"
)

func report(db *store.Store, task store.Task, note string) (string, error) {
	steps, err := db.ListSteps(task.ID)
	if err != nil {
		return "", err
	}
	artifacts, err := db.ListArtifacts(task.ID)
	if err != nil {
		return "", err
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", task.Goal)
	if note != "" {
		fmt.Fprintf(&b, "%s\n\n", note)
	}
	b.WriteString("## Steps\n\n")
	fake := false
	for _, step := range steps {
		fmt.Fprintf(&b, "- **%s** (%s, %s)", step.Title, step.Kind, step.Status)
		if class, ok := step.Meta["failureClass"].(string); ok &&
			step.Status == store.StepFailed && class != "" {
			fmt.Fprintf(&b, " [failure: %s]", class)
		}
		if browser, ok := step.Meta["browser"].(string); ok && browser != "" {
			fmt.Fprintf(&b, " [browser: %s]", browser)
			fake = fake || browser == "fake"
		}
		if step.Summary != "" {
			fmt.Fprintf(&b, " — %s", step.Summary)
		}
		b.WriteString("\n")
	}
	if fake {
		b.WriteString("\n**A browser step ran on the fake browser**, which shows one blank " +
			"pixel and goes nowhere. Nothing it reported about a website is evidence of " +
			"anything. To browse for real, set ERRATA_AGENT_BROWSER=local for Chromium on this machine, or ERRATA_AGENT_BROWSER=kernel with KERNEL_API_KEY.\n")
	}

	b.WriteString("\n## Artifacts\n\n")
	for _, a := range artifacts {
		fmt.Fprintf(&b, "- `%s` %s — %s\n", a.ID, a.Kind, a.Title)
	}

	if usage, err := UsageOf(db, task.ID); err == nil {
		total := usage.Total
		b.WriteString("\n## What it cost\n\n")
		fmt.Fprintf(&b, "%d model calls, %d tool calls, %d browser actions, %s of "+
			"model time.\n", total.ModelCalls, total.ToolCalls, total.Actions,
			(time.Duration(total.WallMs) * time.Millisecond).Round(time.Second))
		if total.InputTokens+total.OutputTokens > 0 {
			fmt.Fprintf(&b, "Tokens: %d in (%d of them cached), %d out.\n",
				total.InputTokens, total.CacheReadTokens, total.OutputTokens)
		}
	}
	return b.String(), nil
}

func money(cents int64) string {
	sign := ""
	if cents < 0 {
		sign, cents = "-", -cents
	}
	return fmt.Sprintf("%s$%d.%02d", sign, cents/100, cents%100)
}
