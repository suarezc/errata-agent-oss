package schema

import "encoding/json"

var DriverDefs = []Def{
	{
		Name:  "browser_handle_dialog",
		Text:  "Handle a dialog",
		Raw:   json.RawMessage(`{"additionalProperties":false,"properties":{"accept":{"description":"Whether to accept the dialog.","type":"boolean"},"promptText":{"description":"The text of the prompt in case of a prompt dialog.","type":["string","null"]}},"required":["accept","promptText"],"type":"object"}`),
		Seats: Worker,
		Flags: NeedsBrowser,
	},
	{
		Name:  "browser_file_upload",
		Text:  "Upload one or multiple files",
		Raw:   json.RawMessage(`{"additionalProperties":false,"properties":{"paths":{"description":"The absolute paths to the files to upload. Can be single file or multiple files. If omitted, file chooser is cancelled.","items":{"type":"string"},"type":["array","null"]}},"required":["paths"],"type":"object"}`),
		Seats: Worker,
		Flags: NeedsBrowser,
	},
	{
		Name:  "browser_navigate",
		Text:  "Navigate to a URL",
		Raw:   json.RawMessage(`{"additionalProperties":false,"properties":{"url":{"description":"The URL to navigate to","type":"string"}},"required":["url"],"type":"object"}`),
		Seats: Worker,
		Flags: NeedsBrowser,
	},
	{
		Name:  "browser_navigate_back",
		Text:  "Go back to the previous page in the history",
		Raw:   json.RawMessage(`{"additionalProperties":false,"properties":{},"required":[],"type":"object"}`),
		Seats: Worker,
		Flags: NeedsBrowser,
	},
	{
		Name:  "browser_drag",
		Text:  "Perform drag and drop between two elements",
		Raw:   json.RawMessage(`{"additionalProperties":false,"properties":{"endElement":{"description":"Human-readable target element description used to obtain the permission to interact with the element","type":["string","null"]},"endTarget":{"description":"Exact target element reference from the page snapshot, or a unique element selector","type":"string"},"startElement":{"description":"Human-readable source element description used to obtain the permission to interact with the element","type":["string","null"]},"startTarget":{"description":"Exact target element reference from the page snapshot, or a unique element selector","type":"string"}},"required":["startTarget","endTarget","endElement","startElement"],"type":"object"}`),
		Seats: Worker,
		Flags: NeedsBrowser,
	},
	{
		Name:  "browser_tabs",
		Text:  "List, create, close, or select a browser tab.",
		Raw:   json.RawMessage(`{"additionalProperties":false,"properties":{"action":{"description":"Operation to perform","enum":["list","new","close","select"],"type":"string"},"index":{"description":"Tab index, used for close/select. If omitted for close, current tab is closed.","type":["number","null"]},"url":{"description":"URL to navigate to in the new tab, used for new.","type":["string","null"]}},"required":["action","index","url"],"type":"object"}`),
		Seats: Worker,
		Flags: NeedsBrowser,
	},
	{
		Name:  "browser_wait_for",
		Text:  "Wait for text to appear or disappear or a specified time to pass",
		Raw:   json.RawMessage(`{"additionalProperties":false,"properties":{"text":{"description":"The text to wait for","type":["string","null"]},"textGone":{"description":"The text to wait for to disappear","type":["string","null"]},"time":{"description":"The time to wait in seconds","type":["number","null"]}},"required":["text","textGone","time"],"type":"object"}`),
		Seats: Worker,
		Flags: NeedsBrowser,
	},
}
