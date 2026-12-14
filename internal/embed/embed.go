package embed

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Role int

const (
	Query Role = iota
	Document
)

type Embedder interface {
	Embed(ctx context.Context, texts []string, role Role) ([][]float32, error)
	Model() string
	Dims() int
}

type Spec struct {
	ID       string
	File     string
	Dims     int
	Tokens   int
	Pooling  string
	query    func(string) string
	document func(title, body string) string
}

const (
	Gemma  = "embeddinggemma-300m"
	MiniLM = "all-minilm-l6-v2"
)

const DefaultModel = Gemma

var Specs = map[string]Spec{
	Gemma: {
		ID: Gemma, File: "embeddinggemma-300M-Q8_0.gguf", Dims: 768, Tokens: 2048,
		Pooling: "mean",
		query:   func(q string) string { return "task: search result | query: " + q },
		document: func(title, body string) string {
			if strings.TrimSpace(title) == "" {
				title = "none"
			}
			return "title: " + title + " | text: " + body
		},
	},
	MiniLM: {
		ID: MiniLM, File: "all-MiniLM-L6-v2-Q8_0.gguf", Dims: 384, Tokens: 512,
		Pooling: "mean",
		query:   func(q string) string { return q },
		document: func(title, body string) string {
			if strings.TrimSpace(title) == "" {
				return body
			}
			return title + "\n" + body
		},
	},
}

func DocumentText(title, body string) string {
	return strings.TrimSpace(strings.ReplaceAll(title, "\n", " ")) + "\n" + body
}

func splitDocument(text string) (string, string) {
	title, body, found := strings.Cut(text, "\n")
	if !found {
		return "", text
	}
	return title, body
}

func (s Spec) format(role Role, text string) string {
	if role == Query {
		return s.query(text)
	}
	title, body := splitDocument(text)
	return s.document(title, body)
}

type Refused struct{ Why string }

func (r *Refused) Error() string { return "embed: the endpoint refused the text: " + r.Why }

func IsRefused(err error) bool {
	var refused *Refused
	return errors.As(err, &refused)
}

const DefaultTimeout = 30 * time.Second

type Client struct {
	Spec Spec

	Timeout time.Duration

	Base func() string

	Key string

	Name string

	Version func() string

	Tokenize bool

	Ready func(ctx context.Context) error

	HTTP *http.Client

	once sync.Once
	tag  string
}

func (c *Client) Model() string {
	c.once.Do(func() {
		c.tag = c.Spec.ID
		if c.Version != nil {
			if version := c.Version(); version != "" {
				c.tag += "@" + version
			}
		}
	})
	return c.tag
}

func (c *Client) Dims() int { return c.Spec.Dims }

func (c *Client) timeout() time.Duration {
	if c.Timeout > 0 {
		return c.Timeout
	}
	return DefaultTimeout
}

func FileVersion(path string) func() string {
	return func() string {
		f, err := os.Open(path)
		if err != nil {
			return ""
		}
		defer f.Close()
		sum := sha256.New()
		if _, err := io.Copy(sum, f); err != nil {
			return ""
		}
		return hex.EncodeToString(sum.Sum(nil))[:12]
	}
}

const headroom = 16

func (c *Client) Embed(ctx context.Context, texts []string, role Role) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	if c.Ready != nil {
		ready, cancel := context.WithTimeout(ctx, c.timeout())
		err := c.Ready(ready)
		cancel()
		if err != nil {
			return nil, errors.New("embed: the embedding endpoint is not up")
		}
	}
	inputs, owner := []string{}, []int{}
	for i, text := range texts {
		pieces, err := c.fit(ctx, text, role)
		if err != nil {
			return nil, err
		}
		for _, piece := range pieces {
			inputs = append(inputs, piece)
			owner = append(owner, i)
		}
	}
	vectors, err := c.post(ctx, inputs)
	if err != nil {
		return nil, err
	}
	out := make([][]float32, len(texts))
	for j, vector := range vectors {
		i := owner[j]
		if out[i] == nil {
			out[i] = make([]float32, len(vector))
		}
		if len(vector) != len(out[i]) {
			return nil, fmt.Errorf("embed: the endpoint answered %d and %d dimensions",
				len(vector), len(out[i]))
		}
		for k, x := range vector {
			out[i][k] += x
		}
	}
	for i := range out {
		if out[i] == nil {
			return nil, errors.New("embed: the endpoint answered fewer vectors than it was sent")
		}
		if c.Spec.Dims > 0 && len(out[i]) != c.Spec.Dims {
			return nil, fmt.Errorf("embed: %s answers %d dimensions, not %d",
				c.Spec.ID, len(out[i]), c.Spec.Dims)
		}
		Normalize(out[i])
	}
	return out, nil
}

func (c *Client) fit(ctx context.Context, text string, role Role) ([]string, error) {
	whole := c.Spec.format(role, text)
	limit := c.Spec.Tokens - headroom
	if !c.Tokenize || c.Spec.Tokens <= 0 || len(whole) <= limit {
		return []string{whole}, nil
	}
	tokens, err := c.tokenize(ctx, whole)
	if err != nil {
		return nil, err
	}
	if len(tokens) <= limit {
		return []string{whole}, nil
	}
	title, body := "", text
	if role == Document {
		title, body = splitDocument(text)
	}
	head, err := c.tokenize(ctx, c.Spec.format(role, DocumentText(title, "")))
	if err != nil {
		return nil, err
	}
	if len(head) > limit/4 {
		titled, err := c.tokenize(ctx, title)
		if err != nil {
			return nil, err
		}
		keep := max(limit/4-(len(head)-len(titled)), 0)
		if keep < len(titled) {
			if title, err = c.detokenize(ctx, titled[:keep]); err != nil {
				return nil, err
			}
		}
		if head, err = c.tokenize(ctx, c.Spec.format(role, DocumentText(title, ""))); err != nil {
			return nil, err
		}
	}
	size := limit - len(head)
	if size < 32 {
		return nil, &Refused{Why: fmt.Sprintf("the title alone fills %d of %d tokens", len(head), limit)}
	}
	bodyTokens, err := c.tokenize(ctx, body)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for start := 0; start < len(bodyTokens); start += size {
		piece, err := c.detokenize(ctx, bodyTokens[start:min(start+size, len(bodyTokens))])
		if err != nil {
			return nil, err
		}
		if role == Document {
			piece = DocumentText(title, piece)
		}
		out = append(out, c.Spec.format(role, piece))
	}
	return out, nil
}

func (c *Client) tokenize(ctx context.Context, text string) ([]int, error) {
	var out struct {
		Tokens []int `json:"tokens"`
	}
	err := c.call(ctx, "/tokenize", map[string]any{"content": text, "add_special": true}, &out)
	return out.Tokens, err
}

func (c *Client) detokenize(ctx context.Context, tokens []int) (string, error) {
	var out struct {
		Content string `json:"content"`
	}
	err := c.call(ctx, "/detokenize", map[string]any{"tokens": tokens}, &out)
	return out.Content, err
}

func (c *Client) post(ctx context.Context, inputs []string) ([][]float32, error) {
	var out struct {
		Data []struct {
			Embedding []float32 `json:"embedding"`
			Index     int       `json:"index"`
		} `json:"data"`
	}
	name := c.Name
	if name == "" {
		name = c.Spec.ID
	}
	if err := c.call(ctx, "/v1/embeddings",
		map[string]any{"input": inputs, "model": name}, &out); err != nil {
		return nil, err
	}
	vectors := make([][]float32, len(inputs))
	for _, d := range out.Data {
		if d.Index < 0 || d.Index >= len(inputs) {
			return nil, fmt.Errorf("embed: the endpoint answered index %d of %d", d.Index, len(inputs))
		}
		vectors[d.Index] = d.Embedding
	}
	for i, v := range vectors {
		if len(v) == 0 {
			return nil, fmt.Errorf("embed: the endpoint answered no vector for input %d", i)
		}
	}
	return vectors, nil
}

func (c *Client) call(ctx context.Context, path string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	base := ""
	if c.Base != nil {
		base = strings.TrimRight(c.Base(), "/")
	}
	if base == "" {
		return errors.New("embed: no endpoint is up")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, base+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	if c.Key != "" {
		request.Header.Set("Authorization", "Bearer "+c.Key)
	}
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: c.timeout()}
	}
	response, err := client.Do(request)
	if err != nil {
		return unreachable(err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, 256<<20))
	if err != nil {
		return err
	}
	if response.StatusCode != http.StatusOK {
		why := fmt.Sprintf("%s answered %d: %s", path, response.StatusCode,
			strings.TrimSpace(string(raw[:min(len(raw), 300)])))
		if response.StatusCode == http.StatusServiceUnavailable ||
			response.StatusCode == http.StatusTooManyRequests {
			return errors.New("embed: " + why)
		}
		return &Refused{Why: why}
	}
	return json.Unmarshal(raw, out)
}

func unreachable(err error) error {
	var timeout interface{ Timeout() bool }
	switch {
	case errors.Is(err, context.Canceled):
		return errors.New("embed: the call was cancelled")
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
		return errors.New("embed: the embedding endpoint timed out")
	case errors.Is(err, syscall.ECONNREFUSED):
		return errors.New("embed: the embedding endpoint refused the connection")
	}
	return errors.New("embed: the embedding endpoint did not answer")
}

func Normalize(v []float32) {
	var sum float64
	for _, x := range v {
		sum += float64(x) * float64(x)
	}
	if sum == 0 {
		return
	}
	scale := float32(1 / math.Sqrt(sum))
	for i := range v {
		v[i] *= scale
	}
}
