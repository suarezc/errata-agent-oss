package schema

import (
	"errata-agent/internal/mcp"
	"errata-agent/internal/model"
)

const (
	LocatorClick  = "click"
	LocatorFill   = "fill"
	LocatorSelect = "select"
	LocatorCheck  = "check"
	LocatorPress  = "press"

	LocatorType = "type"

	LookTool = "look"

	CloseTabTool = "close_tab"
)

var LocatorRoles = []string{
	"button", "link", "textbox", "checkbox", "radio", "combobox", "tab",
	"menuitem", "heading", "option", "listitem", "cell", "img", "dialog",
}

const AddressNote = "The control's address as the tree shows it — id=confirmation, " +
	"name=checkIn, testid=submit, or ref=e12 from the page you just read. Give it when " +
	"you see one; the words are still checked against it."

type ClickArgs struct {
	Role string `json:"role" desc:"What kind of control it is."`
	Name string `json:"name" desc:"The words on it, or its label: \"Book Now\", \"Confirm booking\". Part of the words is enough; more of them is less ambiguous."`
	Nth  *int64 `json:"nth" desc:"Which one, counting from 0, when the name matches several. Null the first time: you will be told how many matched."`
	At   string `json:"at" null:"" desc:"an address"`
}

type FillArgs struct {
	Label string `json:"label" desc:"The field's label: \"Email\", \"Card number\". Empty when the field has none and you are giving its address instead."`
	Text  string `json:"text" desc:"What to put in it."`
	At    string `json:"at" null:"" desc:"an address"`
}

type TypeArgs struct {
	Text string `json:"text" desc:"The whole text to type."`
}

type SelectArgs struct {
	Label  string `json:"label" desc:"The dropdown's label. Empty when it has none and you are giving its address instead."`
	Option string `json:"option" desc:"The option to choose, as it is written."`
	At     string `json:"at" null:"" desc:"an address"`
}

type CheckArgs struct {
	Label string `json:"label" desc:"The control's label. Empty when it has none and you are giving its address instead."`
	At    string `json:"at" null:"" desc:"an address"`
	To    *bool  `json:"to" desc:"The state to leave it in: true to tick it, false to untick it. Null means tick it. A radio button can only be chosen."`
}

type PressArgs struct {
	Key string `json:"key" desc:"The key, in Playwright's spelling: Enter, Escape, ArrowDown, Control+a."`
}

type LookArgs struct {
	Find string `json:"find" null:"" desc:"Words to look for in the page, instead of taking its picture: you are handed the lines of the page that carry them, with the address on each. Plain words, not a pattern."`
	Role string `json:"role" null:"" desc:"What kind of thing to read the words of, when you want one thing rather than the screen."`
	Name string `json:"name" null:"" desc:"The words on the thing to read, or its label: \"Order total\", \"Confirmation\". You are handed its text and nothing else."`
	At   string `json:"at" null:"" desc:"an address"`
	// WholePage chooses the picture handed back: the whole page instead of the window.
	WholePage *bool `json:"whole_page" null:"" desc:"true: the picture handed back is the whole page, top to bottom. Null: the browser window."`
}

type CloseTabArgs struct{}

var Click = Def{
	Name: LocatorClick,
	Text: "Click one control on the page. Name it the way a person names it: " +
		"its role and the words on it. Give `at` where the tree shows the control an " +
		"address. The control is found again at the moment of the click, so this works " +
		"however long ago you last read the page. A name that matches several controls " +
		"is refused and nothing is clicked: name it with more words, or give `nth`. A " +
		"ref from a page you have left stops the call, and is not tried again against " +
		"the words. What comes back is a fresh reading of the page, taken straight " +
		"after the click. Nothing waits for the page, so that reading is often of a " +
		"page still loading or still navigating. It does not prove the click did what " +
		"you wanted. Use `look`, or read the next page, before you say it worked. The " +
		"click is dispatched on the live page and nothing here undoes it. Where a " +
		"click commits the owner — it spends their money, or it sends something out " +
		"of their own space — `ask` them first, and click once they have said yes.",
	Args:  ClickArgs{},
	Tune:  []Tune{Choices("role", LocatorRoles...), Desc("at", AddressNote)},
	Seats: Worker,
	Flags: Submits | NeedsBrowser,
}

var Fill = Def{
	Name: LocatorFill,
	Text: "Type into one field, replacing whatever is in it. Name the field by " +
		"its label. Give `at` where the tree shows the " +
		"field an address: a field with a caption beside it and no label of its own " +
		"has one. A password, a card or anything else the owner has on file goes in " +
		"with `vault_fill`. A name that matches several fields is refused and " +
		"nothing is typed. The " +
		"value is written into the field and nothing more. It does not prove the page " +
		"accepted the value, and it does not prove any validation ran.",
	Args:  FillArgs{},
	Tune:  []Tune{Desc("at", AddressNote)},
	Seats: Worker,
	Flags: NeedsBrowser,
}

var Type = Def{
	Name: LocatorType,
	Text: "Type text into the field that has focus, all of it in one call: a " +
		"note, a reference number, a sentence. Use `fill` where the field has a label. " +
		"Use this where it has none, such as an editor or a search box you just " +
		"clicked. It types wherever focus is and it names no control. It checks " +
		"nothing: it answers with the characters typed even where nothing had focus " +
		"and the keystrokes went nowhere. It waits for nothing, so use `look` to see " +
		"whether the text landed.",
	Args:  TypeArgs{},
	Seats: Worker,
	Flags: NeedsBrowser,
}

var Select = Def{
	Name: LocatorSelect,
	Text: "Choose one option in a dropdown, by the words of the option. Name " +
		"the dropdown by its label or by its address. The option's words must match an " +
		"option on the page. A near miss comes back as a plain driver error, and not " +
		"as a line saying there is no such option. Choosing sets the value and nothing " +
		"more. It does not prove the page reacted: a dependent field, a price or a " +
		"list refreshes on its own time, or not at all. Use `look` before you rely on " +
		"what the choice did.",
	Args:  SelectArgs{},
	Tune:  []Tune{Desc("at", AddressNote)},
	Seats: Worker,
	Flags: NeedsBrowser,
}

var Check = Def{
	Name: LocatorCheck,
	Text: "Set a checkbox, or choose a radio button, by its label or its " +
		"address. `to` false unticks a box instead of ticking it. A radio button can " +
		"only be chosen. A box is a state you set, never a thing you toggle. Use this " +
		"and not `click`. What the owner is then left opted in or out of is what you " +
		"meant, and not what the box happened to be already. It confirms that the " +
		"box is in the state you asked for. It does not prove the page acted on the " +
		"change.",
	Args:  CheckArgs{},
	Tune:  []Tune{Desc("at", AddressNote)},
	Seats: Worker,
	Flags: NeedsBrowser,
}

var Press = Def{
	Name: LocatorPress,
	Text: "Press one key: Enter, Tab, Escape, an arrow. For text, use `fill` or " +
		"`type`. It presses the key wherever focus is. It finds no control, it waits " +
		"for nothing, and it answers that it pressed whether or not anything was " +
		"listening. Enter on a form is a submit, so treat it as a click on the control " +
		"that form submits.",
	Args:  PressArgs{},
	Seats: Worker,
	Flags: Submits | NeedsBrowser,
}

var Look = Def{
	Name: LookTool,
	Text: "Look at the page without changing it. With nothing given, it hands back a " +
		"picture of the browser window as it is now, with the words of whatever dialog is " +
		"in front of it. With `whole_page`, the picture it hands back is the whole page, " +
		"top to bottom. It stores both pictures as artifacts and names both. Use the " +
		"window where the page and what you expected disagree. A " +
		"control you can see is reported missing. A message makes no sense. A button " +
		"did nothing. The picture and the tree can disagree, and that is what the " +
		"picture is for. The picture proves what is painted. The tree proves what " +
		"is in the page. Give it `find` and it searches the page for those words " +
		"instead, and answers with the lines that carry them and their addresses. It " +
		"matches the plain words and not a pattern, and it shows at most twelve lines. " +
		"Give it a `role` and `name`, or an `at`, and it reads that one thing's " +
		"visible words: a total, a confirmation number, a heading. It does not read a " +
		"field's current value, and it does not read a label that is only an " +
		"attribute. Whichever you ask for, it changes nothing.",
	Args:  LookArgs{},
	Tune:  []Tune{Choices("role", LocatorRoles...), Desc("at", AddressNote)},
	Seats: Worker,
	Flags: NeedsBrowser,
}

var CloseTab = Def{
	Name: CloseTabTool,
	Text: "Close the tab you are on and go back to the one before it. Use it " +
		"when you are finished with a page: a receipt read, a help article read, a " +
		"search you have taken what you need from. What is then open is what you are " +
		"working on. It refuses where this is the only tab there is. The tab " +
		"closes first. Where going back then fails, the tab is gone all the same, and " +
		"you are on a tab the answer names in its tab line. It closes the tab whatever " +
		"the tab was doing, and a page part-way through a submit is closed with the " +
		"rest.",
	Args:  CloseTabArgs{},
	Seats: Worker,
	Flags: NeedsBrowser,
}

var HandDefs = []Def{Click, Fill, Type, Select, Check, Press}

func LocatorDefs() []model.ToolDef {
	out := make([]model.ToolDef, 0, len(HandDefs))
	for _, hand := range HandDefs {
		out = append(out, hand.With(Desc("at", AddressNote)).ToolDef())
	}
	return out
}

func LookDef() model.ToolDef { return Look.With(Desc("at", AddressNote)).ToolDef() }

func CloseTabDef() model.ToolDef { return CloseTab.ToolDef() }

func BrowserToolDefs(tools []mcp.Tool) []model.ToolDef {
	out := make([]model.ToolDef, 0, len(tools))
	for _, tool := range tools {
		out = append(out, model.ToolDef{
			Name:        tool.Name,
			Description: oneLine(tool.Description),
			Parameters:  model.Strictify(tool.InputSchema),
		})
	}
	return out
}

func IsLocatorTool(name string) bool {
	for _, hand := range HandDefs {
		if hand.Name == name {
			return true
		}
	}
	return false
}
