package boxes

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const Timeout = 30 * time.Second

type Client struct {
	Config Config

	HTTP *http.Client
}

func NewClient(cfg Config) *Client {
	transport := http.DefaultTransport
	if cfg.Insecure {
		transport = &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		}
	}
	return &Client{Config: cfg, HTTP: &http.Client{Transport: transport, Timeout: Timeout}}
}

type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("the Proxmox API answered %d: %s", e.Status, e.Message)
}

var ErrNoSuchVM = errors.New("no such VM")

func (c *Client) Clone(ctx context.Context, vmid int, name, description string) error {
	form := url.Values{
		"newid": {strconv.Itoa(vmid)},
		"name":  {name},
		"pool":  {PoolName},
		"full":  {"0"},
	}
	if description != "" {
		form.Set("description", description)
	}
	body, err := c.call(ctx, http.MethodPost,
		fmt.Sprintf("/nodes/%s/qemu/%d/clone", c.node(), TemplateVMID), form)
	if err != nil {
		return err
	}
	return c.waitTask(ctx, upidOf(body))
}

func (c *Client) Start(ctx context.Context, vmid int) error {
	body, err := c.call(ctx, http.MethodPost,
		fmt.Sprintf("/nodes/%s/qemu/%d/status/start", c.node(), vmid), nil)
	if err != nil {
		return err
	}
	return c.waitTask(ctx, upidOf(body))
}

func (c *Client) Stop(ctx context.Context, vmid int) error {
	body, err := c.call(ctx, http.MethodPost,
		fmt.Sprintf("/nodes/%s/qemu/%d/status/stop", c.node(), vmid), nil)
	if err != nil {
		return err
	}
	return c.waitTask(ctx, upidOf(body))
}

func (c *Client) Destroy(ctx context.Context, vmid int) error {
	form := url.Values{
		"purge":                      {"1"},
		"destroy-unreferenced-disks": {"1"},
	}
	body, err := c.call(ctx, http.MethodDelete,
		fmt.Sprintf("/nodes/%s/qemu/%d", c.node(), vmid), form)
	if errors.Is(err, ErrNoSuchVM) {

		return nil
	}
	if err != nil {
		return err
	}
	return c.waitTaskFor(ctx, upidOf(body), destroyWait)
}

// destroyWait bounds one destroy task and DestroyHeld as a whole. The host holds
// the VMID's config and lock until its destroy task ends.
var (
	destroyWait = 3 * time.Minute
	heldPoll    = 2 * time.Second
)

// DestroyHeld stops and destroys every VM in the pool that names holds, and
// returns the ones it destroyed. It returns nil only once the pool holds none of
// them; a destroy the host refuses is tried again until destroyWait. It refuses
// names that overlap DefaultNames, so it never takes a live box.
func (c *Client) DestroyHeld(ctx context.Context, names Names) ([]Member, error) {
	if err := names.Check(); err != nil {
		return nil, err
	}
	if names.overlaps(DefaultNames) {
		return nil, fmt.Errorf("%s%d-%d overlaps the live boxes, %s%d-%d", names.Prefix,
			names.First, names.Last, DefaultNames.Prefix, DefaultNames.First, DefaultNames.Last)
	}
	deadline := time.Now().Add(destroyWait)
	destroyed := []Member{}
	gone := map[int]bool{}
	var failed []error
	for pass := 0; ; pass++ {
		members, err := c.Pool(ctx)
		if err != nil {
			return destroyed, err
		}
		held := []Member{}
		for _, member := range members {
			if names.Holds(member) {
				held = append(held, member)
			}
		}
		if len(held) == 0 {
			return destroyed, nil
		}
		if time.Now().After(deadline) {
			vmids := []string{}
			for _, member := range held {
				vmids = append(vmids, strconv.Itoa(member.VMID))
			}
			return destroyed, fmt.Errorf("the pool still holds %s after %s: %w",
				strings.Join(vmids, " "), destroyWait, errors.Join(failed...))
		}
		if pass > 0 {
			select {
			case <-ctx.Done():
				return destroyed, ctx.Err()
			case <-time.After(heldPoll):
			}
		}
		failed = nil
		for _, member := range held {
			_ = c.Stop(ctx, member.VMID)
			if err := c.Destroy(ctx, member.VMID); err != nil {
				failed = append(failed, fmt.Errorf("%s (%d): %w", member.Name, member.VMID, err))
				continue
			}
			if !gone[member.VMID] {
				gone[member.VMID] = true
				destroyed = append(destroyed, member)
			}
		}
	}
}

func (c *Client) Status(ctx context.Context, vmid int) (string, error) {
	body, err := c.call(ctx, http.MethodGet,
		fmt.Sprintf("/nodes/%s/qemu/%d/status/current", c.node(), vmid), nil)
	if err != nil {
		return "", err
	}
	var answer struct {
		Data struct {
			Status string `json:"status"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		return "", err
	}
	return answer.Data.Status, nil
}

type Member struct {
	VMID int    `json:"vmid"`
	Name string `json:"name"`
}

func (c *Client) Pool(ctx context.Context) ([]Member, error) {
	body, err := c.call(ctx, http.MethodGet, "/pools/"+url.PathEscape(PoolName), nil)
	if err != nil {
		return nil, err
	}
	var answer struct {
		Data struct {
			Members []Member `json:"members"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		return nil, err
	}
	return answer.Data.Members, nil
}

var taskPoll = 250 * time.Millisecond

func upidOf(body []byte) string {
	var answer struct {
		Data string `json:"data"`
	}
	_ = json.Unmarshal(body, &answer)
	if !strings.HasPrefix(answer.Data, "UPID:") {
		return ""
	}
	return answer.Data
}

func (c *Client) waitTask(ctx context.Context, upid string) error {
	return c.waitTaskFor(ctx, upid, Timeout)
}

func (c *Client) waitTaskFor(ctx context.Context, upid string, limit time.Duration) error {
	if upid == "" {
		return nil
	}
	deadline := time.Now().Add(limit)
	for {
		body, err := c.call(ctx, http.MethodGet,
			fmt.Sprintf("/nodes/%s/tasks/%s/status", c.node(), url.PathEscape(upid)), nil)
		if err != nil {
			return err
		}
		var answer struct {
			Data struct {
				Status     string `json:"status"`
				ExitStatus string `json:"exitstatus"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &answer); err != nil {
			return err
		}
		if answer.Data.Status == "stopped" {
			if answer.Data.ExitStatus != "OK" {
				return &APIError{Status: http.StatusInternalServerError,
					Message: answer.Data.ExitStatus}
			}
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the host did not finish %s inside %s", upid, limit)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(taskPoll):
		}
	}
}

func (c *Client) node() string {
	if c.Config.Node == "" {
		return "proxmox"
	}
	return c.Config.Node
}

func (c *Client) call(ctx context.Context, method, path string, form url.Values) ([]byte, error) {
	endpoint := c.Config.URL + "/api2/json" + path
	var reader io.Reader
	switch {
	case len(form) == 0:
	case method == http.MethodPost || method == http.MethodPut:
		reader = strings.NewReader(form.Encode())
	default:

		endpoint += "?" + form.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization",
		"PVEAPIToken="+c.Config.TokenID+"="+c.Config.TokenSecret)
	if reader != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: Timeout}
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 256<<10))
	if res.StatusCode >= 300 {
		message := refusal(body)

		if strings.Contains(message, "does not exist") || res.StatusCode == http.StatusNotFound {
			return nil, fmt.Errorf("%w: %s", ErrNoSuchVM, message)
		}
		return nil, &APIError{Status: res.StatusCode, Message: message}
	}
	return body, nil
}

func refusal(body []byte) string {
	text := strings.TrimSpace(string(body))
	var answer struct {
		Message string         `json:"message"`
		Errors  map[string]any `json:"errors"`
	}
	if err := json.Unmarshal(body, &answer); err == nil {
		if answer.Message != "" {
			text = strings.TrimSpace(answer.Message)
		}
		if len(answer.Errors) > 0 {
			parts := make([]string, 0, len(answer.Errors))
			for name, why := range answer.Errors {
				parts = append(parts, fmt.Sprintf("%s: %v", name, why))
			}
			text = strings.TrimSpace(text + " (" + strings.Join(parts, "; ") + ")")
		}
	}
	if text == "" {
		text = "no reason given"
	}
	if len(text) > 500 {
		text = text[:500]
	}
	return text
}
