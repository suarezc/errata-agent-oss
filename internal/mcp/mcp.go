package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"
)

const ProtocolVersion = "2025-06-18"

const StderrKept = 4000

// stderrWait bounds how long a failed call waits for the server's stderr to
// close before it reports what the server wrote so far.
const stderrWait = 2 * time.Second

var errClosed = errors.New("the MCP client is closed")

type Client struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stderr *tail
	// stderrDone is closed once the server's stderr has been read to its end.
	stderrDone chan struct{}

	mu      sync.Mutex
	nextID  int
	pending map[int]chan json.RawMessage
	failed  error

	server ServerInfo
	closed bool
}

type ServerInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

type Argument struct {
	Name        string
	Type        string
	Required    bool
	Description string
	Enum        []string
}

func (t Tool) Arguments() []Argument {
	var schema struct {
		Properties map[string]struct {
			Type        json.RawMessage `json:"type"`
			Description string          `json:"description"`
			Enum        []string        `json:"enum"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	if err := json.Unmarshal(t.InputSchema, &schema); err != nil {
		return nil
	}
	required := map[string]bool{}
	for _, name := range schema.Required {
		required[name] = true
	}
	out := make([]Argument, 0, len(schema.Properties))
	for name, property := range schema.Properties {
		out = append(out, Argument{
			Name:        name,
			Type:        looseType(property.Type),
			Required:    required[name],
			Description: property.Description,
			Enum:        property.Enum,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Required != out[j].Required {
			return out[i].Required
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func looseType(raw json.RawMessage) string {
	var one string
	if err := json.Unmarshal(raw, &one); err == nil {
		return one
	}
	var many []string
	if err := json.Unmarshal(raw, &many); err == nil && len(many) > 0 {
		return strings.Join(many, "|")
	}
	return ""
}

type CallResult struct {
	Text string

	IsError bool

	Images []Image
}

type Image struct {
	Base64 string
	MIME   string
}

func Start(ctx context.Context, name string, args ...string) (*Client, error) {
	return StartIn(ctx, "", name, args...)
}

func StartIn(ctx context.Context, dir, name string, args ...string) (*Client, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("could not run %s: %w", name, err)
	}
	client := &Client{cmd: cmd, stdin: stdin, stderr: &tail{}, stderrDone: make(chan struct{}),
		pending: map[int]chan json.RawMessage{}}
	go func() {
		_, _ = io.Copy(client.stderr, stderr)
		close(client.stderrDone)
	}()
	go client.read(stdout)
	return client, nil
}

func (c *Client) Server() ServerInfo { return c.server }

func (c *Client) Stderr() string { return c.stderr.String() }

func (c *Client) read(stdout io.Reader) {
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 32<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var frame struct {
			ID *int `json:"id"`
		}
		if err := json.Unmarshal([]byte(line), &frame); err != nil || frame.ID == nil {
			continue
		}
		c.mu.Lock()
		waiting := c.pending[*frame.ID]
		delete(c.pending, *frame.ID)
		c.mu.Unlock()
		if waiting != nil {
			waiting <- json.RawMessage(line)
		}
	}
	err := scanner.Err()
	if err == nil {
		err = io.EOF
	}
	c.fail(err)
}

func (c *Client) fail(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failed == nil {
		c.failed = err
	}
	for id, waiting := range c.pending {
		close(waiting)
		delete(c.pending, id)
	}
}

func (c *Client) call(ctx context.Context, method string, params any, into any) error {
	c.mu.Lock()
	if c.failed != nil {
		err := c.failed
		c.mu.Unlock()
		return c.dead(err)
	}
	c.nextID++
	id := c.nextID
	answer := make(chan json.RawMessage, 1)
	c.pending[id] = answer
	c.mu.Unlock()

	request := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
	if params != nil {
		request["params"] = params
	}
	if err := c.write(request); err != nil {
		if errors.Is(err, errClosed) {
			return err
		}
		return c.dead(err)
	}

	select {
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return ctx.Err()
	case line, ok := <-answer:
		if !ok {
			return c.dead(errors.New("the MCP server stopped answering"))
		}
		var envelope struct {
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(line, &envelope); err != nil {
			return fmt.Errorf("%s answered with something that is not JSON-RPC: %s", method, head(string(line)))
		}
		if envelope.Error != nil {
			return fmt.Errorf("%s: %s (%d)", method, envelope.Error.Message, envelope.Error.Code)
		}
		if into == nil {
			return nil
		}
		return json.Unmarshal(envelope.Result, into)
	}
}

// dead names what the server wrote on stderr. A server that exits closes its
// stdout and stderr in no fixed order, so it waits for stderr to close.
func (c *Client) dead(err error) error {
	select {
	case <-c.stderrDone:
	case <-time.After(stderrWait):
	}
	if complaint := strings.TrimSpace(c.stderr.String()); complaint != "" {
		return fmt.Errorf("%w: %s", err, head(complaint))
	}
	return err
}

func (c *Client) write(message any) error {
	line, err := json.Marshal(message)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errClosed
	}
	_, err = c.stdin.Write(append(line, '\n'))
	return err
}

func (c *Client) Initialize(ctx context.Context) (ServerInfo, error) {
	var result struct {
		ProtocolVersion string     `json:"protocolVersion"`
		ServerInfo      ServerInfo `json:"serverInfo"`
	}
	err := c.call(ctx, "initialize", map[string]any{
		"protocolVersion": ProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "errata-agent", "version": "0"},
	}, &result)
	if err != nil {
		return ServerInfo{}, err
	}
	c.server = result.ServerInfo

	_ = c.write(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	return result.ServerInfo, nil
}

func (c *Client) Tools(ctx context.Context) ([]Tool, error) {
	var result struct {
		Tools []Tool `json:"tools"`
	}
	if err := c.call(ctx, "tools/list", map[string]any{}, &result); err != nil {
		return nil, err
	}
	return result.Tools, nil
}

func (c *Client) Call(ctx context.Context, name string, args map[string]any) (CallResult, error) {
	if args == nil {
		args = map[string]any{}
	}
	var result callContent
	if err := c.call(ctx, "tools/call",
		map[string]any{"name": name, "arguments": args}, &result); err != nil {
		return CallResult{}, err
	}
	return result.callResult(), nil
}

// callContent is a tools/call result's content, as every revision writes it.
type callContent struct {
	Content []struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		Data     string `json:"data"`
		MimeType string `json:"mimeType"`
	} `json:"content"`
	IsError bool `json:"isError"`
}

func (result callContent) callResult() CallResult {
	out := CallResult{IsError: result.IsError}
	var text []string
	for _, part := range result.Content {
		switch part.Type {
		case "text":
			text = append(text, part.Text)
		case "image":
			mime := part.MimeType
			if strings.TrimSpace(mime) == "" {
				mime = "image/png"
			}
			out.Images = append(out.Images, Image{Base64: part.Data, MIME: mime})
		}
	}
	out.Text = strings.Join(text, "\n")
	return out
}

func (c *Client) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	c.mu.Unlock()

	_ = c.stdin.Close()
	done := make(chan error, 1)
	go func() { done <- c.cmd.Wait() }()
	select {
	case <-done:
		return nil
	case <-time.After(3 * time.Second):
		if c.cmd.Process != nil {
			_ = c.cmd.Process.Kill()
		}
		<-done
		return nil
	}
}

type tail struct {
	mu   sync.Mutex
	text []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.text = append(t.text, p...)
	if len(t.text) > StderrKept {
		t.text = t.text[len(t.text)-StderrKept:]
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.text)
}

func head(text string) string {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\n", " "))
	if len(text) > 300 {
		return text[:300] + "…"
	}
	return text
}
