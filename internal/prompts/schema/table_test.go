package schema

import (
	"strings"
	"testing"
)

func TestEachSeatGetsItsToolsInTableOrder(t *testing.T) {
	for _, want := range []struct {
		what     string
		got      []string
		expected []string
	}{
		{"the agent", Names(Seated(Agent)),
			[]string{Read, Web, Open,
				LedgerList, WakeList, WorkerList, StandingList,
				SearchRecord, SearchTranscripts, SQL,
				RevokeSession, LoginCode, CalendarEvents, CalendarAdd, MailSearch, MailRead,
				MailSend, MailDraft,
				TellTool, ReactTool, WriteTool, PrintTool, SpawnTool, SteerTool, DismissTool,
				OweTool, SettleTool, FeedbackTool, WakeTool, UnwakeTool,
				VaultListTool, RequestFromOwnerTool, GoogleConnectTool,
				MCPConnectTool, MCPToolsTool, MCPCallTool, ShareArtifactTool}},
		{"a worker", Names(Seated(Worker)),
			[]string{Read, Web, Open, SearchRecord, SearchTranscripts, SQL,
				RevokeSession, CalendarEvents, MailSearch, MailRead,
				BrowserOpenTool, WriteTool, PrintTool, AskTool,
				VaultListTool, RequestFromOwnerTool, GoogleConnectTool, VaultFillTool,
				ShareArtifactTool,
				"browser_handle_dialog", "browser_file_upload", "browser_navigate",
				"browser_navigate_back", "browser_drag",
				"browser_tabs", "browser_wait_for",
				LocatorClick, LocatorFill, LocatorType, LocatorSelect, LocatorCheck,
				LocatorPress, LookTool, CloseTabTool,
				CredentialsStoreTool, CredentialsDeleteTool}},
		{"the reading tools a set can run", Names(Carrying(Reads)),
			[]string{Read, Web, Open,
				LedgerList, WakeList, WorkerList, StandingList,
				SearchRecord, SearchTranscripts, SQL,
				CalendarEvents, MailSearch, MailRead}},
	} {
		if strings.Join(want.got, ", ") != strings.Join(want.expected, ", ") {
			t.Errorf("%s holds %v, want %v", want.what, want.got, want.expected)
		}
	}
}

func TestTheAgentListsTheVaultAndAsksTheOwnerButFillsNothing(t *testing.T) {
	agent, worker := map[string]bool{}, map[string]bool{}
	for _, def := range Seated(Agent) {
		agent[def.Name] = true
	}
	for _, def := range Seated(Worker) {
		worker[def.Name] = true
	}
	for _, name := range []string{VaultListTool, RequestFromOwnerTool} {
		if !agent[name] {
			t.Errorf("the agent is not offered %s, so the owner cannot reach it", name)
		}
	}
	if agent[VaultFillTool] {
		t.Errorf("the agent is offered %s, which fills where the worker fills", VaultFillTool)
	}
	for _, name := range []string{VaultListTool, RequestFromOwnerTool, VaultFillTool} {
		if !worker[name] {
			t.Errorf("a worker is not offered %s on its first step", name)
		}
	}
}

func TestTheHandsAreInTheWorkersListFromTheFirstStep(t *testing.T) {
	held := map[string]bool{}
	for _, def := range Seated(Worker) {
		held[def.Name] = true
	}
	for _, name := range []string{LocatorClick, LocatorFill, LocatorType, LocatorSelect,
		LocatorCheck, LocatorPress, LookTool, CloseTabTool, "browser_tabs", VaultFillTool,
		CredentialsStoreTool, CredentialsDeleteTool} {
		if !held[name] {
			t.Errorf("a worker with no browser open is not offered %s", name)
		}
		if !Flagged(name, NeedsBrowser) {
			t.Errorf("%s does not say it needs a page under it", name)
		}
	}

	for _, name := range []string{VaultListTool, RequestFromOwnerTool, ShareArtifactTool,
		Read, Open, BrowserOpenTool} {
		if Flagged(name, NeedsBrowser) {
			t.Errorf("%s claims to need a page and does not", name)
		}
	}
}

func TestTheFlagsSayWhatTheSwitchesUsedTo(t *testing.T) {
	for _, want := range []struct {
		flag    Flag
		carries []string
		not     []string
	}{
		{Reads,
			[]string{Read, Web, Open, SearchRecord,
				CalendarEvents, MailSearch, MailRead},
			[]string{LookTool, WriteTool, TellTool, BrowserOpenTool, LocatorClick}},
		{OwnWriting,
			[]string{Read, SearchRecord, WriteTool, PrintTool,
				TellTool,
				OweTool, SettleTool, FeedbackTool, WakeTool, UnwakeTool, RevokeSession},
			[]string{Web, Open, CalendarEvents, MailSearch, MailRead, BrowserOpenTool,
				ShareArtifactTool, VaultListTool, LocatorClick}},
		{Trails,
			[]string{Web, Open, CalendarEvents, MailSearch, MailRead},
			[]string{Read, SearchRecord}},
		{Submits,
			[]string{LocatorClick, LocatorPress},
			[]string{LocatorFill, LocatorType, LocatorSelect, LocatorCheck, LookTool}},
	} {
		for _, name := range want.carries {
			if !Flagged(name, want.flag) {
				t.Errorf("%s does not carry the flag it used to be named under", name)
			}
		}
		for _, name := range want.not {
			if Flagged(name, want.flag) {
				t.Errorf("%s carries a flag it was never named under", name)
			}
		}
	}
}

func TestTheDriversToolsAreInTheTableAndAnUnknownNameIsNot(t *testing.T) {
	if _, known := Of("browser_navigate"); !known {
		t.Error("the driver's own tool is not in the table")
	}
	if !Seats(Worker, "browser_navigate") {
		t.Error("a worker does not hold the driver's own navigation")
	}
	if Seats(Agent, "browser_navigate") {
		t.Error("the agent holds a tool it cannot run")
	}
	if _, known := Of("browser_evaluate"); known {
		t.Error("a name no seat holds is in the table")
	}
}

func TestEveryDefinitionIsWhole(t *testing.T) {
	for _, def := range table {
		if def.Name == "" || def.Text == "" || (def.Args == nil && len(def.Raw) == 0) {
			t.Errorf("%+v is not a whole definition", def.Name)
		}
		if def.Seats == 0 {
			t.Errorf("%s is held by no seat", def.Name)
		}
	}
}

func TestTheMainThreadAndTheWorkerHoldDifferentMaps(t *testing.T) {

	agentOnly := map[string]string{
		LoginCode:    "the owner is let in by the seat they are talking to",
		CalendarAdd:  "an event goes on the owner's calendar when the owner asks for it",
		MailSend:     "an email goes out from the owner's mailbox when the owner asks for it, the same as calendar_add",
		MailDraft:    "a draft in the owner's mailbox is made for the owner, the same as mail_send",
		TellTool:     "the agent is the one voice the owner hears",
		ReactTool:    "as above: the tapback lands on the owner's own message",
		SpawnTool:    "delegation is one deep: a worker works, it does not hire",
		SteerTool:    "the answer to a worker's question comes from the seat that asked the owner",
		DismissTool:  "the seat that hired a worker is the one that stops it",
		StandingList: "a worker is given the standing documents in its brief, and reads one with standing_read",
		OweTool:      "the ledger is what this agent owes the owner, and a worker owes them nothing",
		SettleTool:   "as above",
		FeedbackTool: "a report waits on the owner's yes, and only the agent can ask them",
		LedgerList:   "as above",
		WakeTool:     "the standing clock outlives every span, and a worker's clock is its brief",
		UnwakeTool:   "as above",
		WakeList:     "as above",
		WorkerList:   "the workers are the agent's own hires, and a worker does not hire",
		MCPConnectTool: "a sign-in link and a service's page go to the owner by tell, which only the agent holds " +
			"(AGENT-TO-AGENT.md §7 unit 3, 2026-10-19)",
		MCPToolsTool: "as above",
		MCPCallTool:  "as above",
	}
	workerOnly := map[string]string{
		BrowserOpenTool: "the browser is the work, and the agent hires for it",
		AskTool:         "only a seat with no way to the owner needs one",
		VaultFillTool:   "a field is filled by the seat that opened the page it is on",
	}
	names := func(seat Seat) map[string]bool {
		held := map[string]bool{}
		for _, def := range Seated(seat) {
			held[def.Name] = true
		}
		return held
	}
	agent, worker := names(Agent), names(Worker)

	for _, def := range table {
		if def.Has(NeedsBrowser) {
			workerOnly[def.Name] = "a page is acted on by the seat that opened it"
		}
	}

	for name, why := range agentOnly {
		if !agent[name] {
			t.Errorf("the agent does not hold %s: %s", name, why)
		}
		if worker[name] {
			t.Errorf("a worker holds %s — %s", name, why)
		}
	}
	for name, why := range workerOnly {
		if !worker[name] {
			t.Errorf("a worker does not hold %s: %s", name, why)
		}
		if agent[name] {
			t.Errorf("the agent holds %s — %s", name, why)
		}
	}
	for name := range agent {
		if _, apart := agentOnly[name]; !apart && !worker[name] {
			t.Errorf("the agent holds %s and a worker does not", name)
		}
	}
	for name := range worker {
		if _, apart := workerOnly[name]; !apart && !agent[name] {
			t.Errorf("a worker holds %s and the agent does not", name)
		}
	}
}

func TestNoModelSeatIsOfferedAWayIntoThePreferencesDocument(t *testing.T) {
	for _, gone := range []string{"remember", "forget"} {
		if _, known := Of(gone); known {
			t.Errorf("%q is still in the one table", gone)
		}
		for _, seat := range []struct {
			what string
			defs []string
		}{
			{"the agent", Names(Seated(Agent))},
			{"a worker", Names(Seated(Worker))},
			{"the writer", Names(Seated(Writer))},
		} {
			for _, name := range seat.defs {
				if name == gone {
					t.Errorf("%s is offered %q", seat.what, gone)
				}
			}
		}
	}

	writer := Names(Seated(Writer))
	if strings.Join(writer, ", ") != ComposeTool {
		t.Errorf("the writer holds %v", writer)
	}
}
