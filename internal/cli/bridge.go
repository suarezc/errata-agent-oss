package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

type bridge struct {
	base   string
	token  string
	client *http.Client
}

const callTimeout = 2 * time.Minute

const refusalLimit = 64 << 10

func newBridge() (*bridge, error) {
	base := strings.TrimSpace(os.Getenv(urlVar))
	if base == "" {
		return nil, &misuse{urlVar + " is unset. It names the server this box calls, " +
			"for example http://10.0.0.5:3839"}
	}
	parsed, err := url.Parse(base)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, &misuse{fmt.Sprintf("%s is %q, which is not an http or https address", urlVar, base)}
	}
	return &bridge{
		base:   strings.TrimRight(base, "/"),
		token:  strings.TrimSpace(os.Getenv(tokenVar)),
		client: &http.Client{Timeout: callTimeout},
	}, nil
}

func (b *bridge) get(path string, query url.Values) (io.ReadCloser, error) {
	resp, err := b.do(http.MethodGet, path, query, "", nil)
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

// call sends body and decodes the server's JSON answer into into.
func (b *bridge) call(method, path string, query url.Values, contentType string,
	body io.Reader, into any) error {

	resp, err := b.do(method, path, query, contentType, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(into); err != nil {
		return &unreachable{"the server's answer could not be read: " + err.Error()}
	}
	return nil
}

func (b *bridge) do(method, path string, query url.Values, contentType string,
	body io.Reader) (*http.Response, error) {

	address := b.base + path
	if len(query) > 0 {
		address += "?" + query.Encode()
	}
	req, err := http.NewRequest(method, address, body)
	if err != nil {
		return nil, &misuse{err.Error()}
	}
	if b.token != "" {
		req.Header.Set("Authorization", "Bearer "+b.token)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return nil, &unreachable{fmt.Sprintf("%s could not be reached: %v", b.base, err)}
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		return nil, &refusal{serverSaid(resp)}
	}
	return resp, nil
}

func serverSaid(resp *http.Response) string {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, refusalLimit))
	var said struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(body, &said); err == nil && strings.TrimSpace(said.Error) != "" {
		return said.Error
	}
	if text := strings.TrimSpace(string(body)); text != "" {
		return text
	}
	return resp.Status
}
