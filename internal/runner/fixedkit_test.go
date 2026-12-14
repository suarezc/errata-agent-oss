package runner

import (
	"encoding/json"
	"strings"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
)

func handsFor(t *testing.T, s *scripted, seat schema.Seat) *Hands {
	t.Helper()
	set := s.runner.tools(s.task.ID, s.step.ID)
	secrets := s.runner.secretsFor(s.step.ID)
	t.Cleanup(func() { s.runner.forgetSecrets(s.step.ID) })
	caller := &Caller{
		Store: s.store, Models: s.runner.Models, LogPath: s.runner.logPathOf(s.step),
		StepID: s.step.ID, Secrets: secrets, HostedSearch: set.Hosted,
	}
	return s.runner.OpenHands(s.task, s.step, caller, set, secrets, "", seat)
}

func TestAWorkersTableIsTheSameBeforeAndAfterABrowserOpens(t *testing.T) {
	s := scriptedStep(t, "open the order page")
	hands := handsFor(t, s, schema.Worker)
	before := schema.Names(hands.Defs())

	for _, name := range []string{schema.LocatorClick, schema.LookTool, "browser_tabs",
		schema.CredentialsStoreTool, schema.VaultListTool} {
		if !strings.Contains(strings.Join(before, ","), name) {
			t.Errorf("a worker with no browser is not offered %s: %v", name, before)
		}
	}
	opened, failure := s.runner.openBrowser(t.Context(), s.task, s.step, hands.kit.caller,
		hands.kit.eventIDs, hands.kit.secrets, hands.trail)
	if failure != nil {
		t.Fatalf("the browser would not open: %+v", failure)
	}
	t.Cleanup(func() { opened.close(t.Context()) })
	hands.kit.browser = opened
	after := schema.Names(hands.Defs())
	if strings.Join(before, ", ") != strings.Join(after, ", ") {
		t.Errorf("the table changed when the browser opened:\nbefore %v\nafter  %v",
			before, after)
	}
}

func TestAHandWithNoBrowserAnswersWithTheFact(t *testing.T) {
	s := scriptedStep(t, "click the thing")
	hands := handsFor(t, s, schema.Worker)
	for _, call := range []model.FunctionCall{
		{Name: schema.LocatorClick, Arguments: json.RawMessage(
			`{"role":"button","name":"Book","nth":null,"at":null}`)},
		{Name: schema.LookTool, Arguments: json.RawMessage(
			`{"find":null,"role":null,"name":null,"at":null}`)},
		{Name: schema.CredentialsDeleteTool, Arguments: json.RawMessage(`{"name":"x"}`)},
	} {
		out, _, err := hands.Run(t.Context(), call)
		if err != nil {
			t.Fatalf("%s failed the run: %v", call.Name, err)
		}
		if out.Output != NoBrowserOpen {
			t.Errorf("%s with no browser answered %q", call.Name, out.Output)
		}
	}
}

func TestTheVaultToolsRunWithNoBrowserOpen(t *testing.T) {
	s := scriptedStep(t, "ask for the card")
	hands := handsFor(t, s, schema.Worker)
	out, _, err := hands.Run(t.Context(), model.FunctionCall{
		Name: schema.VaultListTool, Arguments: json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatalf("vault_list failed the run: %v", err)
	}
	if !strings.Contains(out.Output, schema.ReasonNotOnThisServer) {
		t.Errorf("vault_list on a server with no vault answered %q", out.Output)
	}
}

func TestTheMainThreadListsTheVaultAndAsksTheOwnerButFillsNoField(t *testing.T) {
	s := scriptedStep(t, "tell the owner what their password is")
	hands := handsFor(t, s, schema.Agent)
	held := map[string]bool{}
	for _, name := range schema.Names(hands.Defs()) {
		held[name] = true
	}
	for _, name := range []string{schema.RequestFromOwnerTool, schema.VaultListTool} {
		if !held[name] {
			t.Errorf("the main thread is not offered %s", name)
		}
	}
	if held[schema.VaultFillTool] {
		t.Errorf("the main thread is offered %s, and it has no page to fill",
			schema.VaultFillTool)
	}

	out, _, err := hands.Run(t.Context(), model.FunctionCall{
		Name: schema.VaultListTool, Arguments: json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatalf("vault_list failed the run: %v", err)
	}
	if !strings.Contains(out.Output, schema.ReasonNotOnThisServer) {
		t.Errorf("vault_list on a server with no vault answered %q", out.Output)
	}

	out, _, err = hands.Run(t.Context(), model.FunctionCall{
		Name: schema.VaultFillTool, Arguments: json.RawMessage(
			`{"kind":"card","name":"0042","field":"number","label":"Card number","at":null}`),
	})
	if err != nil {
		t.Fatalf("the call failed the run: %v", err)
	}
	if !strings.Contains(out.Output, `there is no tool called "vault_fill"`) {
		t.Errorf("the main thread's answer was %q", out.Output)
	}
	if !strings.Contains(out.Output, schema.TellTool) ||
		!strings.Contains(out.Output, schema.SpawnTool) {
		t.Errorf("the refusal did not list the main thread's own table: %q", out.Output)
	}
}
