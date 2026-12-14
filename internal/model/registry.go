package model

import (
	"fmt"
	"os"
	"strings"
	"sync"
)

const (
	EnvProvider = "ERRATA_AGENT_MODEL_PROVIDER"

	EnvModel = "ERRATA_AGENT_MODEL"

	EnvEffort = "ERRATA_AGENT_EFFORT"

	EnvWriterEffort = "ERRATA_AGENT_WRITER_EFFORT"

	EnvVerdictModel = "ERRATA_AGENT_VERDICT_MODEL"

	EnvVerdictEffort = "ERRATA_AGENT_VERDICT_EFFORT"

	EnvServiceTier = "ERRATA_AGENT_SERVICE_TIER"

	EnvOpenRouterKey = "OPENROUTER_API_KEY"

	EnvOpenAIKey = "ERRATA_AGENT_OPENAI_API_KEY"

	EnvOpenAIBaseURL = "ERRATA_AGENT_OPENAI_BASE_URL"

	EnvCodexOAuth = "ERRATA_AGENT_CODEX_OAUTH"

	EnvCodexOAuthToken = "ERRATA_AGENT_CODEX_OAUTH_TOKEN"
)

const (
	ProviderMock             = "mock"
	ProviderOpenAICompatible = "openai-compatible"
	ProviderCodexOAuth       = CodexOAuthProviderID
	ProviderResponses        = ResponsesProviderID
)

const LegacyOpenRouterProvider = "openrouter"

var ProviderIDs = []string{ProviderMock, ProviderOpenAICompatible, ProviderCodexOAuth, ProviderAnthropic, ProviderResponses}

const (
	DefaultModel = "gpt-5.6-sol"

	DefaultEffort = "high"
)

func setting(name string) string { return strings.TrimSpace(os.Getenv(name)) }

type Seat string

const (
	SeatAgent Seat = "agent"

	SeatWorker Seat = "worker"

	SeatWriter Seat = "writer"

	// SeatVerdict settles a watch's trigger and stop condition at a fire. It
	// is the one seat that may run on a model of its own.
	SeatVerdict Seat = "verdict"
)

var Seats = []Seat{SeatAgent, SeatWorker, SeatWriter, SeatVerdict}

func SelectedProvider() string {
	switch id := strings.TrimSpace(os.Getenv(EnvProvider)); id {
	case ProviderMock, ProviderOpenAICompatible, ProviderCodexOAuth, ProviderAnthropic, ProviderResponses:
		return id
	case LegacyOpenRouterProvider:
		return ProviderOpenAICompatible
	case "":
		return ProviderMock
	default:
		return id
	}
}

func RunsTools(id string) bool {
	switch id {
	case ProviderMock, ProviderOpenAICompatible, ProviderCodexOAuth, ProviderAnthropic, ProviderResponses:
		return true
	}
	return false
}

func ModelFor(seat Seat) string {
	id, _ := ModelSource(seat)
	return id
}

// ModelSource returns the seat's model and the setting it was read from, or
// "" where the model is a default in code.
func ModelSource(seat Seat) (string, string) {
	if seat == SeatVerdict {
		if v := setting(EnvVerdictModel); v != "" {
			return v, EnvVerdictModel
		}
		if DefaultVerdictModel != "" {
			return DefaultVerdictModel, ""
		}
	}
	if v := setting(EnvModel); v != "" {
		return v, EnvModel
	}
	return DefaultModel, ""
}

func EffortFor(seat Seat) string {
	switch seat {
	case SeatWriter:
		if v := setting(EnvWriterEffort); v != "" {
			return v
		}
		return DefaultWriterEffort
	case SeatVerdict:
		if v := setting(EnvVerdictEffort); v != "" {
			return v
		}
		if DefaultVerdictEffort != "" {
			return DefaultVerdictEffort
		}
	}
	if v := setting(EnvEffort); v != "" {
		return v
	}
	return DefaultEffort
}

const DefaultWriterEffort = "medium"

// DefaultVerdictModel and DefaultVerdictEffort apply where their settings are
// unset. An empty one runs the verdict seat on the agent's model or effort.
// Luna at medium got every `trial verdict` case right that terra at high got
// right, at a tenth of the cost.
var (
	DefaultVerdictModel  = "gpt-5.6-luna"
	DefaultVerdictEffort = "medium"
)

type Settings struct {
	Model         string `json:"model"`
	Effort        string `json:"effort"`
	WriterEffort  string `json:"writerEffort"`
	VerdictModel  string `json:"verdictModel"`
	VerdictEffort string `json:"verdictEffort"`
	Tier          string `json:"tier,omitempty"`
	_             struct{}
}

func Current() Settings {
	return Settings{
		Model: ModelFor(SeatAgent), Effort: EffortFor(SeatAgent),
		WriterEffort: EffortFor(SeatWriter),
		VerdictModel: ModelFor(SeatVerdict), VerdictEffort: EffortFor(SeatVerdict),
		Tier: ServiceTier(),
	}
}

func (s Settings) Line() string {
	said := fmt.Sprintf("model %s · effort %s · writer effort %s",
		s.Model, s.Effort, s.WriterEffort)
	if s.VerdictModel != "" && (s.VerdictModel != s.Model || s.VerdictEffort != s.Effort) {
		said += fmt.Sprintf(" · verdict %s at %s", s.VerdictModel, s.VerdictEffort)
	}
	if s.Tier != "" {
		said += " · tier " + s.Tier
	}
	return said
}

func ServiceTier() string { return strings.TrimSpace(os.Getenv(EnvServiceTier)) }

func MissingKeyMessage(id string) string {
	switch id {
	case ProviderOpenAICompatible:
		return fmt.Sprintf("no key for an OpenAI-spec endpoint — set %s (or %s) "+
			"and, for anywhere but OpenRouter, %s; or store a %q credential",
			EnvOpenAIKey, EnvOpenRouterKey, EnvOpenAIBaseURL, ProviderOpenAICompatible)
	case ProviderCodexOAuth:
		return fmt.Sprintf("no ChatGPT sign-in — set %s or store a %q credential",
			EnvCodexOAuth, ProviderCodexOAuth)
	case ProviderResponses:
		return fmt.Sprintf("no API key for the Responses endpoint — set %s and, for Azure, %s; "+
			"or store an %q credential", EnvResponsesKey, EnvResponsesBaseURL, ProviderResponses)
	case ProviderAnthropic:
		return fmt.Sprintf("no Anthropic API key — set %s or store an %q credential",
			EnvAnthropicKey, ProviderAnthropic)
	default:
		return fmt.Sprintf("no credentials for %s", id)
	}
}

type Vault interface {
	Load(integration string) (string, bool)
	Store(integration, label, secret string) error
}

type Registry struct {
	Vault Vault
	// SharedSignIn reads the ChatGPT sign-in another process holds and
	// refreshes. When set, it replaces the vault's sign-in and this process
	// never refreshes it.
	SharedSignIn func() (string, bool)

	MockRules []MockRule

	MockHostedSearch bool
	// MockNoDomainFilter makes the mock's hosted search take no domain list.
	MockNoDomainFilter bool

	mu      sync.Mutex
	clients map[string]Provider
}

func NewRegistry(vault Vault) *Registry {
	return &Registry{Vault: vault, clients: map[string]Provider{}}
}

func (r *Registry) credential(integration string, envVars ...string) (string, bool) {
	for _, name := range envVars {
		if v := strings.TrimSpace(os.Getenv(name)); v != "" {
			return v, true
		}
	}
	if r.Vault == nil {
		return "", false
	}
	return r.Vault.Load(integration)
}

func (r *Registry) codexSignIn() (string, bool) {
	if r.SharedSignIn != nil {
		return r.SharedSignIn()
	}
	return r.credential(ProviderCodexOAuth, EnvCodexOAuthToken, EnvCodexOAuth)
}

func (r *Registry) SignedIn() bool {
	blob, ok := r.codexSignIn()
	if !ok {
		return false
	}
	_, err := ParseCodexCredentials(blob)
	return err == nil
}

func OpenAIBaseURL() string {
	if v := strings.TrimSpace(os.Getenv(EnvOpenAIBaseURL)); v != "" {
		return v
	}
	return OpenRouterBaseURL
}

func (r *Registry) openAIKey() (string, bool) {
	if secret, ok := r.credential(ProviderOpenAICompatible, EnvOpenAIKey, EnvOpenRouterKey); ok {
		return secret, true
	}
	if r.Vault == nil {
		return "", false
	}
	return r.Vault.Load(LegacyOpenRouterProvider)
}

func (r *Registry) hasOpenAIEndpoint() bool {
	if strings.TrimSpace(os.Getenv(EnvOpenAIBaseURL)) != "" {
		return true
	}
	_, ok := r.openAIKey()
	return ok
}

func (r *Registry) Selected() string {
	if id := strings.TrimSpace(os.Getenv(EnvProvider)); id != "" {
		return SelectedProvider()
	}
	if r.SignedIn() {
		return ProviderCodexOAuth
	}
	if r.hasOpenAIEndpoint() {
		return ProviderOpenAICompatible
	}
	if _, ok := r.credential(ProviderAnthropic, EnvAnthropicKey); ok {
		return ProviderAnthropic
	}
	return ProviderMock
}

func (r *Registry) For(seat Seat) (Provider, string, error) {
	provider, err := r.Get(r.Selected())
	if err != nil {
		return nil, "", err
	}
	return provider, ModelFor(seat), nil
}

func (r *Registry) HasWebSearch(seat Seat) bool {
	if r == nil {
		return false
	}
	provider, _, err := r.For(seat)
	if err != nil {
		return false
	}
	return HasWebSearch(provider)
}

// DomainFilter returns why the seat's hosted search takes no domain list, or nil.
func (r *Registry) DomainFilter(seat Seat) error {
	if r == nil {
		return fmt.Errorf("there is no model registry")
	}
	provider, _, err := r.For(seat)
	if err != nil {
		return err
	}
	return DomainFilter(provider)
}

func (r *Registry) CheckModels() error {
	selected := r.Selected()
	if selected == ProviderAnthropic {
		id, knob := ModelSource(SeatAgent)
		if strings.HasPrefix(id, "claude-") {
			return nil
		}
		if knob == "" {
			knob = "the built-in default"
		}
		return fmt.Errorf("%s=%s is not a Claude model; the %s provider needs a claude- model id in %s",
			knob, id, ProviderAnthropic, EnvModel)
	}
	if selected != ProviderCodexOAuth {
		return nil
	}
	for _, seat := range []Seat{SeatAgent, SeatVerdict} {
		id, knob := ModelSource(seat)
		if OffersCodexOAuthModel(id) {
			continue
		}
		if knob == "" {
			knob = "the built-in default"
		}
		return fmt.Errorf("%s=%s is not a model this sign-in offers; it offers: %s",
			knob, id, strings.Join(CodexOAuthModels, ", "))
	}
	return nil
}

func (r *Registry) Get(id string) (Provider, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.clients == nil {
		r.clients = map[string]Provider{}
	}
	if client, ok := r.clients[id]; ok {
		return client, nil
	}
	client, err := r.create(id)
	if err != nil {
		return nil, err
	}
	r.clients[id] = client
	return client, nil
}

const MissingSignInMessage = "not signed in — run `errata-agent login`"

func (r *Registry) create(id string) (Provider, error) {
	switch id {
	case ProviderMock:
		mock := NewMock(r.MockRules...)
		mock.Hosted = r.MockHostedSearch
		mock.NoDomainFilter = r.MockNoDomainFilter
		return mock, nil
	case ProviderOpenAICompatible:
		key, ok := r.openAIKey()
		if !ok && strings.TrimSpace(os.Getenv(EnvOpenAIBaseURL)) == "" {
			return nil, fmt.Errorf("%s", MissingKeyMessage(id))
		}
		return NewOpenAICompatibleProvider(key, OpenAIBaseURL()), nil
	case ProviderCodexOAuth:
		blob, ok := r.codexSignIn()
		if !ok {
			return nil, fmt.Errorf("%s", MissingKeyMessage(id))
		}
		provider, err := NewCodexOAuthProvider(blob)
		if err != nil {
			return nil, err
		}
		if r.SharedSignIn != nil {
			provider.Reload = r.SharedSignIn
		} else if r.Vault != nil {

			provider.Save = func(creds CodexCredentials) error {
				return r.Vault.Store(ProviderCodexOAuth, CodexOAuthLabel, creds.JSON())
			}
		}
		return provider, nil
	case ProviderAnthropic:
		key, ok := r.credential(ProviderAnthropic, EnvAnthropicKey)
		if !ok {
			return nil, fmt.Errorf("%s", MissingKeyMessage(id))
		}
		return NewAnthropicProvider(key, AnthropicBaseURLSetting()), nil
	case ProviderResponses:
		key, ok := r.credential(ProviderResponses, EnvResponsesKey)
		if !ok {
			return nil, fmt.Errorf("%s", MissingKeyMessage(id))
		}
		return NewResponsesProvider(key, ResponsesBaseURL()), nil
	}
	return nil, fmt.Errorf("unknown provider: %s (one of %s)", id, strings.Join(ProviderIDs, ", "))
}

func (r *Registry) Invalidate(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.clients, id)
}

func Label(id string) string {
	switch id {
	case ProviderMock:
		return "mock"
	case ProviderOpenAICompatible:

		host := (&OpenAICompatibleProvider{BaseURL: OpenAIBaseURL()}).Host()
		if host == openRouterHost {
			return "OpenRouter"
		}
		if host == "" {
			return "OpenAI-compatible"
		}
		return host
	case ProviderCodexOAuth:
		return "Codex (signed in)"
	case ProviderAnthropic:
		return "Anthropic"
	case ProviderResponses:
		if strings.Contains(ResponsesBaseURL(), ".azure.com") {
			return "Azure OpenAI"
		}
		return "OpenAI API"
	}
	return id
}
