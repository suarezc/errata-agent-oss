package model

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

// ResponsesProviderID sends the codex-oauth request, billed to an API key, to
// OpenAI's Responses API or to an Azure OpenAI resource's /openai/v1, where a
// model name is a deployment name.
const ResponsesProviderID = "openai-responses"

const (
	EnvResponsesKey     = "ERRATA_AGENT_RESPONSES_API_KEY"
	EnvResponsesBaseURL = "ERRATA_AGENT_RESPONSES_BASE_URL"

	DefaultResponsesBaseURL = "https://api.openai.com/v1"

	// EnvContact is who a site or provider can write to about this server's
	// requests: an address or a URL. It is sent in the User-Agent.
	EnvContact = "ERRATA_AGENT_CONTACT"

	DefaultContact = "+https://github.com/suarezc/errata-agent-oss"

	responsesRefusedMessage = "the Responses endpoint refused the API key — check " + EnvResponsesKey
)

type ResponsesProvider struct {
	APIKey  string
	BaseURL string
	HTTP    Doer
}

func NewResponsesProvider(apiKey, baseURL string) *ResponsesProvider {
	return &ResponsesProvider{APIKey: apiKey, BaseURL: baseURL}
}

func ResponsesBaseURL() string {
	if v := strings.TrimSpace(os.Getenv(EnvResponsesBaseURL)); v != "" {
		return v
	}
	return DefaultResponsesBaseURL
}

func (p *ResponsesProvider) ID() string { return ResponsesProviderID }

func (p *ResponsesProvider) HostedSearch() bool { return true }

func (p *ResponsesProvider) DomainFilter() error { return (&CodexOAuthProvider{}).DomainFilter() }

// ListModels is empty: an Azure resource's models are its deployment names.
func (p *ResponsesProvider) ListModels(context.Context) ([]string, error) { return nil, nil }

func (p *ResponsesProvider) url() string {
	base := strings.TrimSpace(p.BaseURL)
	if base == "" {
		base = DefaultResponsesBaseURL
	}
	return strings.TrimRight(base, "/") + "/responses"
}

func (p *ResponsesProvider) Complete(ctx context.Context, input ModelInput, model string, onStream func(StreamEvent)) (ModelOutput, error) {
	return responsesCall{provider: ResponsesProviderID, attempt: p.attempt,
		refused: responsesRefusedMessage, rateLimitsPass: true}.complete(ctx, input, model, onStream)
}

func (p *ResponsesProvider) attempt(ctx context.Context, body []byte, model string, onStream func(StreamEvent)) (ModelOutput, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.url(), bytes.NewReader(body))
	if err != nil {
		return ModelOutput{}, err
	}
	req.Header.Set("authorization", "Bearer "+p.APIKey)
	req.Header.Set("user-agent", UserAgent())
	return sendResponses(doerOr(p.HTTP), req, ResponsesProviderID, model, onStream)
}

// responsesCall is one provider's way to send BuildCodexOAuthRequest's body.
type responsesCall struct {
	provider string
	attempt  func(ctx context.Context, body []byte, model string, onStream func(StreamEvent)) (ModelOutput, error)
	// renew replaces a credential the endpoint refused and reports whether
	// there is a new one to try. Nil, a refused credential ends the call.
	renew   func(context.Context) bool
	refused string
	// rateLimitsPass retries a 429 like a 5xx: an API key's rate limit lifts
	// within seconds, and a ChatGPT plan's usage limit does not.
	rateLimitsPass bool
}

func (c responsesCall) complete(ctx context.Context, input ModelInput, model string, onStream func(StreamEvent)) (ModelOutput, error) {
	started := time.Now()

	ctx, done := context.WithTimeout(ctx, CallDeadline())
	defer done()
	body, err := json.Marshal(BuildCodexOAuthRequest(input, model))
	if err != nil {
		return ModelOutput{}, err
	}

	for try := 0; ; try++ {
		out, err := c.attempt(ctx, body, model, onStream)
		var failure *codexFailure
		if errors.As(err, &failure) {
			failure.provider = c.provider
		}
		if errors.As(err, &failure) && failure.status == http.StatusUnauthorized {
			if c.renew == nil || !c.renew(ctx) {
				return ModelOutput{}, errors.New(c.refused)
			}
			out, err = c.attempt(ctx, body, model, onStream)
			if errors.As(err, &failure) && failure.status == http.StatusUnauthorized {
				return ModelOutput{}, errors.New(c.refused)
			}
		}
		if err == nil {
			out.DurationMs = time.Since(started).Milliseconds()
			return out, nil
		}

		limited := errors.As(err, &failure) && failure.status == http.StatusTooManyRequests
		if errors.As(err, &failure) && failure.quota() && !(c.rateLimitsPass && limited) {
			return ModelOutput{}, errors.New(failure.message())
		}
		retry := errors.As(err, &failure) && (failure.worthRetrying() || (c.rateLimitsPass && limited))
		if try >= len(retryPauses) || !retry {
			return ModelOutput{}, err
		}
		log.Printf("model.retry: %s: %v — try %d of %d in %s",
			c.provider, err, try+1, len(retryPauses), retryPauses[try])
		select {
		case <-ctx.Done():
			return ModelOutput{}, err
		case <-time.After(retryPauses[try]):
		}
	}
}

// sendResponses posts req, which carries its credential, and reads the stream.
func sendResponses(doer Doer, req *http.Request, provider, model string, onStream func(StreamEvent)) (ModelOutput, error) {
	req.Header.Set("content-type", "application/json")
	req.Header.Set("accept", "text/event-stream")
	resp, err := doer.Do(req)
	if err != nil {
		if errors.Is(req.Context().Err(), context.DeadlineExceeded) {
			return ModelOutput{}, &codexFailure{status: 0, body: fmt.Sprintf(
				"the model call did not come back inside %s (%s)",
				CallDeadline(), EnvCallDeadline)}
		}
		return ModelOutput{}, &codexFailure{status: 0, body: err.Error()}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4000))
		return ModelOutput{}, newCodexFailure(resp.StatusCode, string(raw))
	}
	return readResponsesStream(resp.Body, provider, model, onStream)
}

// UserAgent is the User-Agent this server sends: its name and the contact.
func UserAgent() string {
	contact := strings.TrimSpace(os.Getenv(EnvContact))
	if contact == "" {
		contact = DefaultContact
	}
	return "errata-agent (" + contact + ")"
}
