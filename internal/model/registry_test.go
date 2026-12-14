package model

import (
	"strings"
	"testing"
)

func clearEnv(t *testing.T) {
	t.Helper()
	names := []string{
		EnvProvider, EnvModel, EnvEffort, EnvWriterEffort, EnvServiceTier,
		EnvOpenRouterKey, EnvOpenAIKey, EnvOpenAIBaseURL,
		EnvCodexOAuth, EnvCodexOAuthToken, EnvCodexWebSearchTool,
		EnvVerdictModel, EnvVerdictEffort,
		EnvAnthropicKey, EnvAnthropicBaseURL,
		EnvResponsesKey, EnvResponsesBaseURL,
	}
	for _, name := range names {
		t.Setenv(name, "")
	}
}

// noVerdictDefault empties the verdict seat's defaults in code for one test.
func noVerdictDefault(t *testing.T) {
	t.Helper()
	was, wasEffort := DefaultVerdictModel, DefaultVerdictEffort
	DefaultVerdictModel, DefaultVerdictEffort = "", ""
	t.Cleanup(func() { DefaultVerdictModel, DefaultVerdictEffort = was, wasEffort })
}

func TestTheVerdictSeatUnsetRunsOnTheAgentsModelAndEffort(t *testing.T) {
	clearEnv(t)
	noVerdictDefault(t)
	if ModelFor(SeatVerdict) != DefaultModel || EffortFor(SeatVerdict) != DefaultEffort {
		t.Errorf("the verdict seat runs on %s at %s, want the agent's %s at %s",
			ModelFor(SeatVerdict), EffortFor(SeatVerdict), DefaultModel, DefaultEffort)
	}
	t.Setenv(EnvModel, "gpt-5.6-terra")
	t.Setenv(EnvEffort, "medium")
	if ModelFor(SeatVerdict) != "gpt-5.6-terra" || EffortFor(SeatVerdict) != "medium" {
		t.Errorf("the verdict seat runs on %s at %s, want the agent's settings",
			ModelFor(SeatVerdict), EffortFor(SeatVerdict))
	}
	if id, knob := ModelSource(SeatVerdict); id != "gpt-5.6-terra" || knob != EnvModel {
		t.Errorf("the verdict model reads as %q from %q", id, knob)
	}
	if line := Current().Line(); strings.Contains(line, "verdict") {
		t.Errorf("a verdict seat on the agent's settings is said apart: %s", line)
	}
}

func TestTheVerdictSettingsMoveTheVerdictSeatAndOnlyIt(t *testing.T) {
	clearEnv(t)
	noVerdictDefault(t)
	t.Setenv(EnvModel, "gpt-5.6-terra")
	t.Setenv(EnvVerdictModel, "gpt-5.6-luna")
	t.Setenv(EnvVerdictEffort, "low")
	if ModelFor(SeatVerdict) != "gpt-5.6-luna" || EffortFor(SeatVerdict) != "low" {
		t.Errorf("the verdict seat runs on %s at %s", ModelFor(SeatVerdict),
			EffortFor(SeatVerdict))
	}
	if id, knob := ModelSource(SeatVerdict); id != "gpt-5.6-luna" || knob != EnvVerdictModel {
		t.Errorf("the verdict model reads as %q from %q", id, knob)
	}
	for _, seat := range []Seat{SeatAgent, SeatWorker, SeatWriter} {
		if got := ModelFor(seat); got != "gpt-5.6-terra" {
			t.Errorf("%s runs on %q, want the agent's model", seat, got)
		}
	}
	for _, seat := range []Seat{SeatAgent, SeatWorker} {
		if got := EffortFor(seat); got != DefaultEffort {
			t.Errorf("%s runs at %q, want %q", seat, got, DefaultEffort)
		}
	}
	if got := EffortFor(SeatWriter); got != DefaultWriterEffort {
		t.Errorf("the writer runs at %q", got)
	}
	registry := NewRegistry(nil)
	if _, id, _ := registry.For(SeatVerdict); id != "gpt-5.6-luna" {
		t.Errorf("the registry hands the verdict seat %q", id)
	}
	if _, id, _ := registry.For(SeatAgent); id != "gpt-5.6-terra" {
		t.Errorf("the registry hands the agent %q", id)
	}
	set := Current()
	if set.Model != "gpt-5.6-terra" || set.VerdictModel != "gpt-5.6-luna" ||
		set.VerdictEffort != "low" {
		t.Errorf("the settings = %+v", set)
	}
	if !strings.Contains(set.Line(), "verdict gpt-5.6-luna at low") {
		t.Errorf("the line does not say the verdict seat: %s", set.Line())
	}
}

func TestTheVerdictSeatRunsOnLunaAtMediumByDefault(t *testing.T) {
	clearEnv(t)
	t.Setenv(EnvModel, "gpt-5.6-terra")
	t.Setenv(EnvEffort, "high")
	if ModelFor(SeatVerdict) != "gpt-5.6-luna" || EffortFor(SeatVerdict) != "medium" {
		t.Errorf("the verdict seat runs on %s at %s by default", ModelFor(SeatVerdict),
			EffortFor(SeatVerdict))
	}
	if ModelFor(SeatAgent) != "gpt-5.6-terra" || EffortFor(SeatAgent) != "high" {
		t.Error("the verdict default moved the agent")
	}
	if !OffersCodexOAuthModel(DefaultVerdictModel) {
		t.Errorf("the sign-in does not offer the verdict default %s", DefaultVerdictModel)
	}
	if !strings.Contains(Current().Line(), "verdict gpt-5.6-luna at medium") {
		t.Errorf("the line does not say the verdict seat: %s", Current().Line())
	}
}

func TestTheVerdictDefaultInCodeGivesWayToItsSettings(t *testing.T) {
	clearEnv(t)
	noVerdictDefault(t)
	DefaultVerdictModel, DefaultVerdictEffort = "gpt-5.1-codex-mini", "medium"
	t.Setenv(EnvModel, "gpt-5.6-terra")
	t.Setenv(EnvEffort, "high")
	if id, knob := ModelSource(SeatVerdict); id != "gpt-5.1-codex-mini" || knob != "" {
		t.Errorf("the verdict model reads as %q from %q", id, knob)
	}
	if got := EffortFor(SeatVerdict); got != "medium" {
		t.Errorf("the verdict effort = %q", got)
	}
	if ModelFor(SeatAgent) != "gpt-5.6-terra" || EffortFor(SeatAgent) != "high" {
		t.Error("the verdict default moved the agent")
	}
	t.Setenv(EnvVerdictModel, "gpt-5.6-luna")
	t.Setenv(EnvVerdictEffort, "low")
	if ModelFor(SeatVerdict) != "gpt-5.6-luna" || EffortFor(SeatVerdict) != "low" {
		t.Errorf("the settings did not win over the default: %s at %s",
			ModelFor(SeatVerdict), EffortFor(SeatVerdict))
	}
}

func TestAVerdictModelTheSignInDoesNotOfferIsRefusedByName(t *testing.T) {
	clearEnv(t)
	noVerdictDefault(t)
	registry := NewRegistry(vault{ProviderCodexOAuth: codexBlob("tok", "ref", "acct-1")})
	t.Setenv(EnvVerdictModel, "claude-haiku-5")
	err := registry.CheckModels()
	if err == nil || !strings.Contains(err.Error(), EnvVerdictModel+"=claude-haiku-5") {
		t.Fatalf("a verdict model this sign-in does not offer was answered %v", err)
	}
	t.Setenv(EnvVerdictModel, "gpt-5.6-luna")
	if err := registry.CheckModels(); err != nil {
		t.Errorf("an offered verdict model was refused: %v", err)
	}
}

type vault map[string]string

func (v vault) Load(integration string) (string, bool) {
	secret, ok := v[integration]
	return secret, ok
}

func (v vault) Store(integration, _, secret string) error {
	v[integration] = secret
	return nil
}

func TestTheProviderDefaultsToTheMock(t *testing.T) {
	clearEnv(t)
	if got := SelectedProvider(); got != ProviderMock {
		t.Errorf("provider = %q, want the mock, because it is the only one that needs no account", got)
	}
	provider, model, err := NewRegistry(nil).For(SeatAgent)
	if err != nil {
		t.Fatal(err)
	}
	if provider.ID() != "mock" {
		t.Errorf("provider = %q", provider.ID())
	}
	if model != DefaultModel {
		t.Errorf("the model = %q", model)
	}
}

func TestOneModelAnswersForEveryRole(t *testing.T) {
	clearEnv(t)
	noVerdictDefault(t)
	for _, role := range Seats {
		if got := ModelFor(role); got != DefaultModel {
			t.Errorf("%s = %q, want the one model %q", role, got, DefaultModel)
		}
	}
	t.Setenv(EnvModel, "gpt-5.6-luna")
	for _, role := range Seats {
		if got := ModelFor(role); got != "gpt-5.6-luna" {
			t.Errorf("%s = %q, want what the one setting says", role, got)
		}
	}
}

func TestTheSeatModelKnobsAreGone(t *testing.T) {
	clearEnv(t)
	noVerdictDefault(t)
	t.Setenv(EnvModel, "gpt-5.6-luna")
	for _, gone := range []string{
		"ERRATA_AGENT_WORKER_MODEL", "ERRATA_AGENT_RECORD_MODEL",
		"ERRATA_AGENT_FRONT_MODEL", "ERRATA_AGENT_WORKER_EFFORT",
		"ERRATA_AGENT_FRONT_EFFORT", "ERRATA_AGENT_RECORD_EFFORT",
	} {
		t.Setenv(gone, "gpt-5.6-terra")
	}
	for _, role := range Seats {
		if got := ModelFor(role); got != "gpt-5.6-luna" {
			t.Errorf("%s ran on %q — a seat knob is still read", role, got)
		}
	}
	if got := EffortFor(SeatAgent); got != DefaultEffort {
		t.Errorf("the agent's effort = %q — a seat knob is still read", got)
	}
	if got := EffortFor(SeatWorker); got != DefaultEffort {
		t.Errorf("the worker's effort = %q — a seat knob is still read", got)
	}
	if got := EffortFor(SeatWriter); got != DefaultWriterEffort {
		t.Errorf("the writer's effort = %q — the old knob is still read", got)
	}
}

func TestOneEffortAnswersForEveryRoleButTheWriter(t *testing.T) {
	clearEnv(t)
	for _, role := range []Seat{SeatAgent, SeatWorker} {
		if got := EffortFor(role); got != DefaultEffort {
			t.Errorf("%s = %q, want %q", role, got, DefaultEffort)
		}
	}

	if got := EffortFor(SeatWriter); got != DefaultWriterEffort {
		t.Errorf("the writer = %q, want %q", got, DefaultWriterEffort)
	}
	if DefaultWriterEffort == DefaultEffort {
		t.Error("the writer thinks exactly as hard as the role that does the work")
	}

	t.Setenv(EnvWriterEffort, "low")
	if got := EffortFor(SeatWriter); got != "low" {
		t.Errorf("the writer's own knob = %q", got)
	}

	if got := EffortFor(SeatAgent); got != DefaultEffort {
		t.Errorf("the agent's effort moved with it: %q", got)
	}
}

func TestTheSettingsSayOneModelOnce(t *testing.T) {
	clearEnv(t)
	plain := Current()
	if plain.Model != DefaultModel || plain.Effort != DefaultEffort ||
		plain.WriterEffort != DefaultWriterEffort || plain.Tier != "" {
		t.Errorf("a box with nothing set reads as %+v", plain)
	}
	line := plain.Line()
	for _, want := range []string{
		"model " + DefaultModel, "effort " + DefaultEffort,
		"writer effort " + DefaultWriterEffort,
	} {
		if !strings.Contains(line, want) {
			t.Errorf("the line does not say %q: %s", want, line)
		}
	}
	if strings.Count(line, DefaultModel) != 1 {
		t.Errorf("the model is said more than once: %s", line)
	}
	t.Setenv(EnvServiceTier, "priority")
	t.Setenv(EnvModel, "gpt-5.6-luna")
	t.Setenv(EnvWriterEffort, "low")
	set := Current()
	if set.Tier != "priority" || set.Model != "gpt-5.6-luna" || set.WriterEffort != "low" {
		t.Errorf("the settings = %+v", set)
	}
	for _, want := range []string{"tier priority", "model gpt-5.6-luna", "writer effort low"} {
		if !strings.Contains(set.Line(), want) {
			t.Errorf("the line does not say %q: %s", want, set.Line())
		}
	}
}

func TestAProviderKeyComesFromTheEnvironmentOrTheVaultAndNowhereElse(t *testing.T) {
	clearEnv(t)
	t.Setenv(EnvProvider, ProviderOpenAICompatible)

	_, _, err := NewRegistry(nil).For(SeatAgent)
	if err == nil {
		t.Fatal("a keyless provider was built")
	}
	for _, want := range []string{EnvOpenAIKey, EnvOpenRouterKey, EnvOpenAIBaseURL} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v — want it to name %s", err, want)
		}
	}

	for _, name := range []string{ProviderOpenAICompatible, LegacyOpenRouterProvider} {
		provider, _, err := NewRegistry(vault{name: "sk-from-the-vault"}).For(SeatWorker)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if provider.ID() != ProviderOpenAICompatible {
			t.Errorf("provider = %q", provider.ID())
		}
		if key := provider.(*OpenAICompatibleProvider).APIKey; key != "sk-from-the-vault" {
			t.Errorf("%s: key = %q", name, key)
		}
	}

	t.Setenv(EnvOpenRouterKey, "sk-from-the-environment")
	registry := NewRegistry(vault{ProviderOpenAICompatible: "sk-from-the-vault"})
	client, err := registry.Get(ProviderOpenAICompatible)
	if err != nil {
		t.Fatal(err)
	}
	if key := client.(*OpenAICompatibleProvider).APIKey; key != "sk-from-the-environment" {
		t.Errorf("key came from the wrong place")
	}
}

func TestTheOpenAISpecProviderIsPointedByItsBaseURL(t *testing.T) {
	clearEnv(t)
	if got := OpenAIBaseURL(); got != OpenRouterBaseURL {
		t.Errorf("base URL = %q, want OpenRouter's by default", got)
	}
	if got := Label(ProviderOpenAICompatible); got != "OpenRouter" {
		t.Errorf("label = %q", got)
	}

	t.Setenv(EnvOpenAIBaseURL, "http://192.168.1.50:8000/v1")
	if got := Label(ProviderOpenAICompatible); got != "192.168.1.50:8000" {
		t.Errorf("label = %q — want the endpoint, which is what says who is paying", got)
	}

	provider, err := NewRegistry(nil).Get(ProviderOpenAICompatible)
	if err != nil {
		t.Fatal(err)
	}
	client := provider.(*OpenAICompatibleProvider)
	if client.Host() != "192.168.1.50:8000" || client.isOpenRouter() {
		t.Errorf("host = %q, openrouter = %v", client.Host(), client.isOpenRouter())
	}
	if len(client.Headers) != 0 {
		t.Errorf("OpenRouter's attribution headers went to somebody else: %v", client.Headers)
	}
}

func TestAnUnknownProviderIsNamed(t *testing.T) {
	clearEnv(t)
	t.Setenv(EnvProvider, "gemini")
	_, _, err := NewRegistry(nil).For(SeatWorker)
	if err == nil || !strings.Contains(err.Error(), "gemini") {
		t.Fatalf("err = %v", err)
	}
}

func TestTheProviderIsChosenByWhatTheBoxCanActuallyDo(t *testing.T) {
	clearEnv(t)
	signedIn := vault{ProviderCodexOAuth: codexBlob("tok", "ref", "acct-1")}

	if got := NewRegistry(nil).Selected(); got != ProviderMock {
		t.Errorf("nothing signed in, no endpoint → %q", got)
	}
	if NewRegistry(nil).SignedIn() {
		t.Error("SignedIn with an empty vault")
	}

	if got := NewRegistry(vault{LegacyOpenRouterProvider: "sk-1"}).Selected(); got != ProviderOpenAICompatible {
		t.Errorf("a stored key → %q", got)
	}
	t.Setenv(EnvOpenAIBaseURL, "http://127.0.0.1:8000/v1")
	if got := NewRegistry(nil).Selected(); got != ProviderOpenAICompatible {
		t.Errorf("a base URL and no key → %q", got)
	}

	registry := NewRegistry(signedIn)
	if !registry.SignedIn() {
		t.Error("a stored credential did not read as signed in")
	}
	if got := registry.Selected(); got != ProviderCodexOAuth {
		t.Errorf("signed in → %q, and the sign-in comes first", got)
	}

	junk := NewRegistry(vault{ProviderCodexOAuth: "{not json"})
	if junk.SignedIn() || junk.Selected() != ProviderOpenAICompatible {
		t.Errorf("a junk credential read as a sign-in: %v %q", junk.SignedIn(), junk.Selected())
	}

	t.Setenv(EnvProvider, ProviderMock)
	if got := NewRegistry(signedIn).Selected(); got != ProviderMock {
		t.Errorf("the variable was overruled: %q", got)
	}
	t.Setenv(EnvProvider, LegacyOpenRouterProvider)
	if got := NewRegistry(signedIn).Selected(); got != ProviderOpenAICompatible {
		t.Errorf("the old provider name did not resolve: %q", got)
	}
}

func TestEveryProviderRunsAWorkerStep(t *testing.T) {
	for _, id := range ProviderIDs {
		if !RunsTools(id) {
			t.Errorf("%s cannot run a worker step", id)
		}
	}
	if RunsTools("gemini") {
		t.Error("a provider nothing has written yet claimed native tools")
	}
}

func TestTheSignInMayComeFromTheEnvironment(t *testing.T) {
	clearEnv(t)
	t.Setenv(EnvCodexOAuthToken, codexBlob("tok", "ref", "acct-1"))
	registry := NewRegistry(nil)
	if !registry.SignedIn() || registry.Selected() != ProviderCodexOAuth {
		t.Fatalf("signedIn = %v, provider = %q", registry.SignedIn(), registry.Selected())
	}
	provider, err := registry.Get(ProviderCodexOAuth)
	if err != nil {
		t.Fatal(err)
	}
	if got := provider.(*CodexOAuthProvider).Credentials().AccessToken; got != "tok" {
		t.Errorf("access token = %q", got)
	}
}

func TestTheWriterRunsAtItsOwnEffort(t *testing.T) {
	clearEnv(t)
	if got := EffortFor(SeatWriter); got != DefaultWriterEffort {
		t.Errorf("the writer = %q, want %q", got, DefaultWriterEffort)
	}
	t.Setenv(EnvWriterEffort, "low")
	if got := EffortFor(SeatWriter); got != "low" {
		t.Errorf("the writer's own knob = %q", got)
	}

	if got := EffortFor(SeatWorker); got != DefaultEffort {
		t.Errorf("the worker's effort = %q, want %q", got, DefaultEffort)
	}

	if got := ModelFor(SeatWriter); got != DefaultModel {
		t.Errorf("the writer's model = %q", got)
	}
}

func TestTheKnobsAreTheFourSettings(t *testing.T) {
	if EnvModel != "ERRATA_AGENT_MODEL" || EnvEffort != "ERRATA_AGENT_EFFORT" ||
		EnvWriterEffort != "ERRATA_AGENT_WRITER_EFFORT" ||
		EnvServiceTier != "ERRATA_AGENT_SERVICE_TIER" {
		t.Errorf("the four settings are %q, %q, %q, %q",
			EnvModel, EnvEffort, EnvWriterEffort, EnvServiceTier)
	}
	want := []Seat{SeatAgent, SeatWorker, SeatWriter, SeatVerdict}
	if len(Seats) != len(want) {
		t.Fatalf("roles = %v", Seats)
	}
	for i, role := range want {
		if Seats[i] != role {
			t.Errorf("role %d is %q, want %q", i, Seats[i], role)
		}
	}
}

func TestAModelTheSignInDoesNotOfferIsRefusedByName(t *testing.T) {
	clearEnv(t)
	registry := NewRegistry(vault{ProviderCodexOAuth: codexBlob("tok", "ref", "acct-1")})
	if err := registry.CheckModels(); err != nil {
		t.Fatalf("a box with nothing set was refused: %v", err)
	}
	t.Setenv(EnvModel, "claude-opus-5")
	err := registry.CheckModels()
	if err == nil {
		t.Fatal("a model this sign-in does not offer started the server")
	}
	for _, want := range []string{
		EnvModel + "=claude-opus-5", "is not a model this sign-in offers",
		CodexOAuthModels[0],
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not say %q: %v", want, err)
		}
	}

	t.Setenv(EnvProvider, ProviderMock)
	if err := registry.CheckModels(); err != nil {
		t.Errorf("the mock refused a model: %v", err)
	}
}
