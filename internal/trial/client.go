package trial

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	EnvServer = "ERRATA_AGENT_SERVER"
	EnvToken  = "ERRATA_AGENT_TOKEN"
)

const (
	DefaultServer = "http://127.0.0.1:3839"
	DefaultToken  = "errata-dev"
)

type client struct {
	base  string
	token string
	http  *http.Client
}

func newClient(base, token string, doer *http.Client) *client {
	if doer == nil {

		doer = &http.Client{Timeout: 2 * time.Minute}
	}
	return &client{base: strings.TrimRight(base, "/"), token: token, http: doer}
}

func (c *client) get(ctx context.Context, path string, into any) error {
	return c.do(ctx, http.MethodGet, path, nil, into)
}

func (c *client) post(ctx context.Context, path string, body, into any) error {
	return c.do(ctx, http.MethodPost, path, body, into)
}

func (c *client) put(ctx context.Context, path string, body, into any) error {
	return c.do(ctx, http.MethodPut, path, body, into)
}

func (c *client) do(ctx context.Context, method, path string, body, into any) error {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.base+path, reader)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := c.http.Do(request)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("%s %s: %s — %s", method, path, response.Status,
			strings.TrimSpace(string(raw)))
	}
	if into == nil {
		return nil
	}
	if bytes, ok := into.(*[]byte); ok {
		*bytes = raw
		return nil
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return fmt.Errorf("%s %s answered with something that is not the "+
			"shape this expects: %w", method, path, err)
	}
	return nil
}
