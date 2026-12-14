package boxes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"errata-agent/internal/execd"
	"errata-agent/internal/store"
)

type Session interface {
	Run(ctx context.Context, command string, timeoutMS int) (Result, error)

	Put(ctx context.Context, path, content string) error
}

type Result struct {
	Stdout string
	Stderr string
	Exit   int

	Truncated bool
}

var ErrNoSession = errors.New("no session")

const dialTimeout = 11 * time.Minute

type dialed struct {
	base   string
	token  string
	client *http.Client
}

func Dial(box store.Box, token string) (Session, error) {
	address := strings.TrimSpace(box.Address)
	token = strings.TrimSpace(token)
	if address == "" || token == "" {
		return nil, fmt.Errorf("%w: box %d has not announced itself", ErrNoSession, box.VMID)
	}
	base := address
	if !strings.Contains(base, "://") {
		base = "http://" + address + ":" + strconv.Itoa(execd.DefaultPort)
	}
	if _, err := url.Parse(base); err != nil {
		return nil, fmt.Errorf("%w: box %d announced %q", ErrNoSession, box.VMID, box.Address)
	}
	return &dialed{base: strings.TrimRight(base, "/"), token: token,
		client: &http.Client{Timeout: dialTimeout}}, nil
}

func (d *dialed) Run(ctx context.Context, command string, timeoutMS int) (Result, error) {
	var answer execd.Answer
	if err := d.post(ctx, execd.ExecPath,
		execd.Request{Command: command, TimeoutMS: timeoutMS}, &answer); err != nil {
		return Result{}, err
	}
	return Result{Stdout: answer.Stdout, Stderr: answer.Stderr,
		Exit: answer.Exit, Truncated: answer.Truncated}, nil
}

func (d *dialed) Alive(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.base+execd.HealthPath, nil)
	if err != nil {
		return err
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return fmt.Errorf("its health check failed: %w", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("its health check answered %s", resp.Status)
	}
	return nil
}

func (d *dialed) Put(ctx context.Context, path, content string) error {
	return d.post(ctx, execd.PutPath, execd.PutRequest{Path: path, Content: content}, nil)
}

func (d *dialed) post(ctx context.Context, path string, body, into any) error {
	encoded, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.base+path,
		bytes.NewReader(encoded))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+d.token)
	resp, err := d.client.Do(req)
	if err != nil {
		return fmt.Errorf("the box could not be reached: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("the box refused the call: %s", resp.Status)
	}
	if into == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(into)
}
