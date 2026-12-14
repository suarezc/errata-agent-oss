package schema

import (
	"encoding/json"
	"strings"
)

const (
	MCPConnectTool = "mcp_connect"
	MCPToolsTool   = "mcp_tools"
	MCPCallTool    = "mcp_call"
)

type MCPServerArgs struct {
	Server string `json:"server" desc:"The server's https address, as the service gives it, such as https://demo.errata.example/mcp."`
}

type MCPCallArgs struct {
	Server    string `json:"server" desc:"The server's https address, as mcp_tools was given it."`
	Tool      string `json:"tool" desc:"The tool's name, as mcp_tools listed it."`
	Arguments string `json:"arguments" desc:"The tool's arguments as one JSON object written as text, following the arguments mcp_tools listed for it, such as {\"query\": \"parking\"}. {} for a tool that takes none."`
}

var MCPConnect = Def{
	Name: MCPConnectTool,
	Text: "Make a link that signs this agent in to a remote MCP server. A remote MCP " +
		"server is a service's own tools at an https address, such as a business's " +
		"bookings or messages. Use it when mcp_tools answers signedIn false, and when " +
		"mcp_call answers not_signed_in or signed_out. The answer holds the " +
		"link. Send it to the owner with `tell`, as a message of its own. The owner " +
		"opens it and signs in on the service's own page, where the service may text " +
		"them a code. When they finish, you wake with a note that names the server and " +
		"what the sign-in allows, or says the sign-in did not finish. The link works " +
		"once, for the minutes the answer gives. Signing in again replaces the sign-in " +
		"on file for that server.",
	Args:   MCPServerArgs{},
	Result: MCPConnectResult{},
	Seats:  Agent,
}

type MCPConnectResult struct {
	Status  string   `json:"status" enum:"link|public|refused" desc:"link: link holds the sign-in link for the owner. public: the server takes no sign-in, and mcp_tools and mcp_call reach it as it is. refused: no link was made, for the reason given."`
	Reason  string   `json:"reason,omitempty" enum:"bad_arguments|no_public_address|unreachable|store_error" desc:"bad_arguments: server is not an https address. no_public_address: this agent has no https address for the service to send the owner back to. unreachable: the server or its sign-in did not answer as MCP sets out, and detail says how. store_error: the record did not keep the sign-in."`
	Server  string   `json:"server,omitempty" desc:"The server's address."`
	Link    string   `json:"link,omitempty" desc:"The address the owner opens to sign in. It is on the service's own sign-in page."`
	Scopes  []string `json:"scopes,omitempty" desc:"What the sign-in asks the service to allow, in the service's words."`
	Minutes int      `json:"minutes,omitempty" desc:"How long the link works."`
	Detail  string   `json:"detail,omitempty" desc:"The exact error text."`
}

var MCPTools = Def{
	Name: MCPToolsTool,
	Text: "List the tools a remote MCP server offers, each with its name, its " +
		"description and its arguments. The descriptions are the service's own words. " +
		"A server lists its tools to anyone, and some of them answer only once the " +
		"owner has signed this agent in with `mcp_connect`. `signedIn` says whether " +
		"this agent holds a sign-in for the server. Call a tool with `mcp_call`.",
	Args:   MCPServerArgs{},
	Result: MCPToolsResult{},
	Seats:  Agent,
}

type MCPToolsResult struct {
	Status   string           `json:"status" enum:"ok|refused" desc:"ok: tools holds the server's list. refused: the list was not read, for the reason given."`
	Reason   string           `json:"reason,omitempty" enum:"bad_arguments|signed_out|unreachable|store_error" desc:"bad_arguments: server is not an https address. signed_out: the service refused the sign-in on file, which is now gone. unreachable: the server did not answer as MCP sets out, and detail says how. store_error: the record could not be read."`
	Server   string           `json:"server,omitempty" desc:"The server's address."`
	SignedIn *bool            `json:"signedIn,omitempty" desc:"Set when status is ok. true: this agent holds a sign-in for the server, and the list was read with it. false: this agent holds no sign-in for the server."`
	Tools    []MCPToolListing `json:"tools,omitempty" desc:"The server's tools, in its order."`
	Detail   string           `json:"detail,omitempty" desc:"The exact error text."`
}

type MCPToolListing struct {
	Name        string `json:"name" desc:"The tool's name, which mcp_call takes."`
	Description string `json:"description,omitempty" desc:"What the service says the tool does."`
	Arguments   string `json:"arguments,omitempty" desc:"The tool's arguments as the service gives them: a JSON schema, as text."`
}

var MCPCall = Def{
	Name: MCPCallTool,
	Text: "Call one tool of a remote MCP server, by the name mcp_tools gave it. The " +
		"answer holds what the server answered, in its own words. Some tools need the " +
		"owner first: to type a password, a code or a card on the service's own page. " +
		"Then the answer is input, with that page's address and the service's message. " +
		"The owner opens the page, and what they type goes from them to the service " +
		"alone. Calling the same tool with the same arguments again carries that " +
		"call on, and the server answers whether the owner has finished.",
	Args:   MCPCallArgs{},
	Result: MCPCallResult{},
	Seats:  Agent,
}

type MCPCallResult struct {
	Status  string    `json:"status" enum:"ok|error|input|refused" desc:"ok: content holds the tool's answer. error: the tool answered that it failed, and content holds what it said. input: the server waits on the owner, and input says where. refused: the call did not reach the tool's answer, for the reason given."`
	Reason  string    `json:"reason,omitempty" enum:"bad_arguments|not_signed_in|signed_out|scope|unsupported_input|unreachable|store_error" desc:"bad_arguments: server is not an https address, tool is empty, or arguments is not a JSON object. not_signed_in: the tool answers only once the owner signs this agent in with mcp_connect. signed_out: the service refused the sign-in on file, which is now gone. scope: the sign-in on file does not allow this tool, and scopes names what it needs. unsupported_input: the server asked for something other than a page for the owner to open. unreachable: the server did not answer as MCP sets out, and detail says how. store_error: the record could not be read."`
	Server  string    `json:"server,omitempty" desc:"The server's address."`
	Tool    string    `json:"tool,omitempty" desc:"The tool called."`
	Content string    `json:"content,omitempty" desc:"What the server answered, as it answered it."`
	Cut     bool      `json:"cut,omitempty" desc:"True when content is the start of a longer answer."`
	Input   *MCPInput `json:"input,omitempty" desc:"The page the server waits on the owner to open."`
	Scopes  []string  `json:"scopes,omitempty" desc:"What the service says the call needs the sign-in to allow."`
	Detail  string    `json:"detail,omitempty" desc:"The exact error text."`
}

type MCPInput struct {
	URL     string `json:"url" desc:"The page's address."`
	Host    string `json:"host" desc:"The host the page is on."`
	Message string `json:"message,omitempty" desc:"What the service says the page is for, in its own words."`
}

// MCPCallOf reads mcp_call's arguments; Arguments is the JSON text as given.
func MCPCallOf(args json.RawMessage) MCPCallArgs {
	var in MCPCallArgs
	_ = json.Unmarshal(args, &in)
	return MCPCallArgs{Server: strings.TrimSpace(in.Server), Tool: strings.TrimSpace(in.Tool),
		Arguments: strings.TrimSpace(in.Arguments)}
}

func MCPServerOf(args json.RawMessage) MCPServerArgs {
	var in MCPServerArgs
	_ = json.Unmarshal(args, &in)
	return MCPServerArgs{Server: strings.TrimSpace(in.Server)}
}
