package runner

import (
	"context"
	"encoding/json"
	"net/url"
	"time"
	"unicode/utf8"

	"errata-agent/internal/home"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/remote"
)

// RemoteContentMax is the most of a server's answer one mcp_call result holds.
const RemoteContentMax = 24_000

// The statuses of the remote tools' results.
const (
	RemoteLink   = "link"
	RemotePublic = "public"
	RemoteInput  = "input"
)

func (b ownerTools) remote() remote.Agent {
	return remote.Agent{Store: b.runner.Store, HTTP: b.runner.RemoteHTTP, Base: home.Base(b.runner.Store)}
}

// remoteTools answers mcp_connect, mcp_tools and mcp_call. Each result holds
// what the server said and what the call did, and no token.
func (b ownerTools) remoteTools(ctx context.Context, call model.FunctionCall) toolOutput {
	started := time.Now()
	say := func(out any) toolOutput {
		text := schema.Answer(out)
		b.caller.Tool(b.eventIDs, call.Name, argumentsOf(call), text, time.Since(started))
		return toolOutput{Output: text}
	}
	agent := b.remote()
	switch call.Name {
	case schema.MCPConnectTool:
		in := schema.MCPServerOf(call.Arguments)
		link, fail := agent.Begin(ctx, in.Server, b.eventIDs)
		if fail != nil {
			return say(schema.MCPConnectResult{Status: schema.StatusRefused, Reason: fail.Reason, Server: in.Server,
				Detail: fail.Detail})
		}
		if link.Public {
			return say(schema.MCPConnectResult{Status: RemotePublic, Server: link.Server})
		}
		return say(schema.MCPConnectResult{Status: RemoteLink, Server: link.Server, Link: link.URL,
			Scopes: link.Scopes, Minutes: link.Minutes})

	case schema.MCPToolsTool:
		in := schema.MCPServerOf(call.Arguments)
		listed, fail := agent.Tools(ctx, in.Server, b.eventIDs)
		if fail != nil {
			return say(schema.MCPToolsResult{Status: schema.StatusRefused, Reason: fail.Reason, Server: in.Server,
				Detail: fail.Detail})
		}
		signed := listed.SignedIn
		out := schema.MCPToolsResult{Status: schema.StatusOK, Server: listed.Server, SignedIn: &signed,
			Tools: []schema.MCPToolListing{}}
		for _, tool := range listed.Tools {
			out.Tools = append(out.Tools, schema.MCPToolListing{Name: tool.Name, Description: tool.Description,
				Arguments: string(tool.InputSchema)})
		}
		return say(out)

	case schema.MCPCallTool:
		in := schema.MCPCallOf(call.Arguments)
		out := schema.MCPCallResult{Server: in.Server, Tool: in.Tool}
		called, fail := agent.Call(ctx, in.Server, in.Tool, json.RawMessage(in.Arguments), b.eventIDs)
		if fail != nil {
			out.Status, out.Reason, out.Scopes, out.Detail = schema.StatusRefused, fail.Reason, fail.Scopes, fail.Detail
			return say(out)
		}
		out.Server = called.Server
		reply := called.Reply
		if len(reply.Inputs) > 0 {
			first := reply.Inputs[0]
			host := ""
			if u, err := url.Parse(first.URL); err == nil {
				host = u.Hostname()
			}
			out.Status, out.Input = RemoteInput, &schema.MCPInput{URL: first.URL, Host: host, Message: first.Message}
			return say(out)
		}
		out.Status = schema.StatusOK
		if reply.IsError {
			out.Status = schema.StatusError
		}
		out.Content, out.Cut = clipContent(reply.Text)
		return say(out)
	}
	return say(schema.MCPCallResult{Status: schema.StatusRefused, Reason: schema.ReasonBadArguments})
}

func clipContent(text string) (string, bool) {
	if len(text) <= RemoteContentMax {
		return text, false
	}
	cut := RemoteContentMax
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut], true
}
