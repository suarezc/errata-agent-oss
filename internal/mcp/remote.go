package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"syscall"
	"time"
)

// Revisions a Remote speaks: StatelessVersion first, SessionVersion with
// initialize and a session when the server is older.
const (
	StatelessVersion = "2026-07-28"
	SessionVersion   = "2025-11-25"
)

// ClientInfo is what a Remote says it is on every request.
var ClientInfo = ServerInfo{Name: "errata-agent", Version: "1"}

const (
	remoteBodyMax = 8 << 20
	// JSON-RPC codes that a client reads, from revisions 2026-07-28 and 2025-11-25.
	codeHeaderMismatch     = -32020
	codeUnsupportedVersion = -32022
	codeURLElicitation     = -32042
)

// Remote speaks MCP over Streamable HTTP to one server's endpoint. It sends
// Token as a bearer token when it has one. A Remote serves one goroutine.
type Remote struct {
	URL   string
	Token string
	HTTP  *http.Client

	legacy  bool
	session string
	version string
	nextID  int
}

// AuthError is a 401 or 403 from the server, with its WWW-Authenticate challenge.
type AuthError struct {
	Status    int
	Challenge Challenge
	Message   string
}

func (e *AuthError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("the server answered %d: %s", e.Status, e.Message)
	}
	return fmt.Sprintf("the server answered %d", e.Status)
}

// RPCError is a JSON-RPC error the server answered.
type RPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *RPCError) Error() string { return fmt.Sprintf("%s (%d)", e.Message, e.Code) }

// Input is the server asking for the user before it answers a call. A URL
// mode elicitation names a page the user opens themselves.
type Input struct {
	Key     string
	Method  string
	Mode    string
	Message string
	URL     string
	// State is the requestState the retried call echoes.
	State string
}

// Reply is one tools/call's answer: a result, or Inputs the call waits on.
type Reply struct {
	CallResult
	Structured json.RawMessage
	Inputs     []Input
}

// Retry answers the inputs of an earlier reply when the same call is made again.
type Retry struct {
	State     string
	Responses map[string]any
}

func (r *Remote) client() *http.Client {
	if r.HTTP != nil {
		return r.HTTP
	}
	return PublicClient()
}

// Tools lists the server's tools.
func (r *Remote) Tools(ctx context.Context) ([]Tool, error) {
	var result struct {
		Tools      []Tool `json:"tools"`
		NextCursor string `json:"nextCursor"`
	}
	out := []Tool{}
	cursor := ""
	for page := 0; page < 20; page++ {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		result.Tools, result.NextCursor = nil, ""
		if err := r.rpc(ctx, "tools/list", "", params, nil, &result); err != nil {
			return nil, err
		}
		out = append(out, result.Tools...)
		if cursor = result.NextCursor; cursor == "" {
			break
		}
	}
	return out, nil
}

// Call calls one tool. schema, when known, names the arguments the server
// wants mirrored into headers.
func (r *Remote) Call(ctx context.Context, name string, args json.RawMessage, schema json.RawMessage, retry *Retry) (Reply, error) {
	if len(bytes.TrimSpace(args)) == 0 || string(bytes.TrimSpace(args)) == "null" {
		args = json.RawMessage(`{}`)
	}
	params := map[string]any{"name": name, "arguments": args}
	if retry != nil {
		if retry.State != "" {
			params["requestState"] = retry.State
		}
		if len(retry.Responses) > 0 {
			params["inputResponses"] = retry.Responses
		}
	}
	var result struct {
		callContent
		Structured    json.RawMessage `json:"structuredContent"`
		ResultType    string          `json:"resultType"`
		InputRequests map[string]struct {
			Method string `json:"method"`
			Params struct {
				Mode    string `json:"mode"`
				Message string `json:"message"`
				URL     string `json:"url"`
			} `json:"params"`
		} `json:"inputRequests"`
		RequestState string `json:"requestState"`
	}
	headers := paramHeaders(schema, args)
	err := r.rpc(ctx, "tools/call", name, params, headers, &result)
	var rpcErr *RPCError
	if errors.As(err, &rpcErr) && rpcErr.Code == codeHeaderMismatch && schema == nil {
		if tools, listed := r.Tools(ctx); listed == nil {
			for _, tool := range tools {
				if tool.Name == name && len(tool.InputSchema) > 0 {
					return r.Call(ctx, name, args, tool.InputSchema, retry)
				}
			}
		}
	}
	if errors.As(err, &rpcErr) && rpcErr.Code == codeURLElicitation {
		var data struct {
			Elicitations []struct {
				Mode, URL, Message string
				ElicitationID      string `json:"elicitationId"`
			} `json:"elicitations"`
		}
		_ = json.Unmarshal(rpcErr.Data, &data)
		reply := Reply{}
		for _, one := range data.Elicitations {
			reply.Inputs = append(reply.Inputs, Input{Key: one.ElicitationID, Method: "elicitation/create",
				Mode: one.Mode, Message: one.Message, URL: one.URL})
		}
		if len(reply.Inputs) > 0 {
			return reply, nil
		}
	}
	if err != nil {
		return Reply{}, err
	}
	reply := Reply{CallResult: result.callResult(), Structured: result.Structured}
	if result.ResultType == "input_required" {
		for key, ask := range result.InputRequests {
			reply.Inputs = append(reply.Inputs, Input{Key: key, Method: ask.Method, Mode: ask.Params.Mode,
				Message: ask.Params.Message, URL: ask.Params.URL, State: result.RequestState})
		}
		if len(reply.Inputs) == 0 {
			return Reply{}, errors.New("the server answered input_required with no input request")
		}
		sort.Slice(reply.Inputs, func(i, j int) bool { return reply.Inputs[i].Key < reply.Inputs[j].Key })
	}
	return reply, nil
}

// capabilities is what this client handles: URL mode elicitation only, since
// a form would pass what the user types through the client.
func capabilities() map[string]any {
	return map[string]any{"elicitation": map[string]any{"url": map[string]any{}}}
}

func (r *Remote) rpc(ctx context.Context, method, name string, params map[string]any, extra map[string]string, into any) error {
	if !r.legacy {
		err := r.stateless(ctx, method, name, params, extra, into)
		var older errOlder
		if !errors.As(err, &older) {
			return err
		}
		r.legacy = true
	}
	return r.withSession(ctx, method, name, params, extra, into)
}

// errOlder is a server that did not take a stateless request the way a
// 2026-07-28 server refuses one.
type errOlder struct{ status int }

func (e errOlder) Error() string { return fmt.Sprintf("the server answered %d", e.status) }

func (r *Remote) stateless(ctx context.Context, method, name string, params map[string]any, extra map[string]string, into any) error {
	body := map[string]any{}
	for k, v := range params {
		body[k] = v
	}
	body["_meta"] = map[string]any{
		"io.modelcontextprotocol/protocolVersion":    StatelessVersion,
		"io.modelcontextprotocol/clientCapabilities": capabilities(),
		"io.modelcontextprotocol/clientInfo":         ClientInfo,
	}
	header := map[string]string{"MCP-Protocol-Version": StatelessVersion, "Mcp-Method": method}
	if name != "" {
		header["Mcp-Name"] = headerValue(name)
	}
	for k, v := range extra {
		header[k] = v
	}
	status, raw, err := r.post(ctx, method, body, header)
	if err != nil {
		return err
	}
	answer, parsed := r.answerOf(raw)
	if status == http.StatusBadRequest || status == http.StatusNotFound || status == http.StatusMethodNotAllowed {
		if !parsed || answer.Error == nil || !modernCode(answer.Error.Code) {
			return errOlder{status: status}
		}
		if answer.Error.Code == codeUnsupportedVersion {
			return errOlder{status: status}
		}
	}
	return finish(method, status, answer, parsed, raw, into)
}

func modernCode(code int) bool {
	return code == codeHeaderMismatch || code == codeUnsupportedVersion || code == -32601 || code == -32021
}

func (r *Remote) withSession(ctx context.Context, method, name string, params map[string]any, extra map[string]string, into any) error {
	if r.session == "" && r.version == "" {
		if err := r.initialize(ctx); err != nil {
			return err
		}
	}
	header := map[string]string{"MCP-Protocol-Version": r.version}
	if r.session != "" {
		header["Mcp-Session-Id"] = r.session
	}
	for k, v := range extra {
		header[k] = v
	}
	status, raw, err := r.post(ctx, method, params, header)
	if err != nil {
		return err
	}
	answer, parsed := r.answerOf(raw)
	return finish(method, status, answer, parsed, raw, into)
}

func (r *Remote) initialize(ctx context.Context) error {
	params := map[string]any{"protocolVersion": SessionVersion, "capabilities": capabilities(),
		"clientInfo": ClientInfo}
	status, raw, header, err := r.send(ctx, "initialize", params, map[string]string{})
	if err != nil {
		return err
	}
	answer, parsed := r.answerOf(raw)
	var result struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if err := finish("initialize", status, answer, parsed, raw, &result); err != nil {
		return err
	}
	if result.ProtocolVersion == "" {
		return errors.New("initialize answered no protocol version")
	}
	r.version, r.session = result.ProtocolVersion, header.Get("Mcp-Session-Id")
	note := map[string]string{"MCP-Protocol-Version": r.version}
	if r.session != "" {
		note["Mcp-Session-Id"] = r.session
	}
	_, _, _, _ = r.sendBody(ctx, map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}, note)
	return nil
}

type rpcAnswer struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *RPCError       `json:"error"`
}

func finish(method string, status int, answer rpcAnswer, parsed bool, raw []byte, into any) error {
	if !parsed {
		return fmt.Errorf("%s answered HTTP %d with something that is not JSON-RPC: %s", method, status, head(string(raw)))
	}
	if answer.Error != nil {
		return answer.Error
	}
	if status >= 300 {
		return fmt.Errorf("%s answered HTTP %d", method, status)
	}
	if into == nil || len(answer.Result) == 0 {
		return nil
	}
	if err := json.Unmarshal(answer.Result, into); err != nil {
		return fmt.Errorf("%s answered a result that does not read: %w", method, err)
	}
	return nil
}

func (r *Remote) post(ctx context.Context, method string, params map[string]any, header map[string]string) (int, []byte, error) {
	status, raw, _, err := r.send(ctx, method, params, header)
	return status, raw, err
}

func (r *Remote) send(ctx context.Context, method string, params map[string]any, header map[string]string) (int, []byte, http.Header, error) {
	r.nextID++
	body := map[string]any{"jsonrpc": "2.0", "id": r.nextID, "method": method}
	if params != nil {
		body["params"] = params
	}
	return r.sendBody(ctx, body, header)
}

func (r *Remote) sendBody(ctx context.Context, body any, header map[string]string) (int, []byte, http.Header, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return 0, nil, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.URL, bytes.NewReader(raw))
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if r.Token != "" {
		req.Header.Set("Authorization", "Bearer "+r.Token)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	res, err := r.client().Do(req)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("the server did not answer: %w", err)
	}
	defer res.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(res.Body, remoteBodyMax))
	if err != nil {
		return 0, nil, nil, err
	}
	if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
		fail := &AuthError{Status: res.StatusCode, Challenge: ParseChallenge(res.Header.Get("WWW-Authenticate"))}
		var said rpcAnswer
		if json.Unmarshal(answer, &said) == nil && said.Error != nil {
			fail.Message = said.Error.Message
		}
		return 0, nil, nil, fail
	}
	if strings.HasPrefix(strings.ToLower(res.Header.Get("Content-Type")), "text/event-stream") {
		answer = finalEvent(answer)
	}
	return res.StatusCode, answer, res.Header, nil
}

// answerOf reads the JSON-RPC response for the request just sent.
func (r *Remote) answerOf(raw []byte) (rpcAnswer, bool) {
	var answer rpcAnswer
	if err := json.Unmarshal(bytes.TrimSpace(raw), &answer); err != nil {
		return rpcAnswer{}, false
	}
	return answer, answer.Error != nil || len(answer.Result) > 0
}

// finalEvent is the data of the last event of an SSE stream that holds a
// response: the notifications before it relate to the request and are dropped.
func finalEvent(stream []byte) []byte {
	var last []byte
	var data []string
	flush := func() {
		if len(data) == 0 {
			return
		}
		event := []byte(strings.Join(data, "\n"))
		var probe struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(event, &probe) == nil && probe.Method == "" && len(probe.ID) > 0 {
			last = event
		}
		data = nil
	}
	scanner := bufio.NewScanner(bytes.NewReader(stream))
	scanner.Buffer(make([]byte, 0, 64*1024), remoteBodyMax)
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		switch {
		case line == "":
			flush()
		case strings.HasPrefix(line, "data:"):
			data = append(data, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
	}
	flush()
	return last
}

// headerValue is a value as a header carries it: as given when it is plain
// ASCII, else in the Base64 sentinel form.
func headerValue(value string) string {
	plain := value != "" && strings.TrimSpace(value) == value &&
		!(strings.HasPrefix(value, "=?base64?") && strings.HasSuffix(value, "?="))
	for _, c := range value {
		if c < 0x20 || c > 0x7e {
			plain = false
			break
		}
	}
	if plain {
		return value
	}
	return "=?base64?" + base64.StdEncoding.EncodeToString([]byte(value)) + "?="
}

// paramHeaders mirrors the arguments a tool's schema marks with x-mcp-header
// into Mcp-Param headers. Only top-level properties are read.
func paramHeaders(schema, args json.RawMessage) map[string]string {
	if len(schema) == 0 {
		return nil
	}
	var shape struct {
		Properties map[string]struct {
			Header string `json:"x-mcp-header"`
		} `json:"properties"`
	}
	var values map[string]any
	if json.Unmarshal(schema, &shape) != nil || json.Unmarshal(args, &values) != nil {
		return nil
	}
	out := map[string]string{}
	for name, property := range shape.Properties {
		if property.Header == "" {
			continue
		}
		value, ok := values[name]
		if !ok || value == nil {
			continue
		}
		switch v := value.(type) {
		case string:
			out["Mcp-Param-"+property.Header] = headerValue(v)
		case bool:
			out["Mcp-Param-"+property.Header] = fmt.Sprint(v)
		case float64:
			out["Mcp-Param-"+property.Header] = fmt.Sprintf("%.0f", v)
		}
	}
	return out
}

// PublicClient fetches from public addresses only and follows no redirect, so
// an address the model or a server names cannot reach this machine's network.
func PublicClient() *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second, Control: PublicOnly}
	return &http.Client{
		Timeout: 60 * time.Second,
		Transport: &http.Transport{DialContext: dialer.DialContext, TLSHandshakeTimeout: 10 * time.Second,
			Proxy: nil},
		CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("redirects are not followed") },
	}
}

var sharedAddressSpace = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

// PublicOnly refuses a dial to a loopback, private, link-local, multicast,
// unspecified or shared address.
func PublicOnly(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() || sharedAddressSpace.Contains(ip) {
		return fmt.Errorf("%s is not a public address", host)
	}
	return nil
}

// CheckServerURL returns the server's endpoint as it is called: https, a host,
// no user, no fragment.
func CheckServerURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" {
		return "", errors.New("the address is not a URL with a host")
	}
	if u.Scheme != "https" {
		return "", errors.New("the address is not https")
	}
	u.Scheme, u.Host = "https", strings.ToLower(u.Host)
	return u.String(), nil
}
