package schema

import (
	"sync/atomic"

	"errata-agent/internal/model"
)

var table = theTable()

func theTable() []Def {
	defs := []Def{

		ReadTool,
		WebTool,
		OpenTool,

		LedgerListTool,
		WakeListTool,
		WorkerListTool,
		StandingListTool,
		SearchRecordTool,
		SearchTranscriptsTool,

		SQLTool,

		RevokeSessionTool,
		LoginCodeTool,

		CalendarTool,
		CalendarAddTool,
		MailSearchTool,
		MailReadTool,
		MailSendTool,
		MailDraftTool,

		BashTool,

		BrowserOpen,
		Tell,
		React,
		Write,
		Print,
		Ask,
		Spawn,
		Steer,
		Dismiss,
		Owe,
		Settle,
		Feedback,

		Wake,
		Unwake,

		VaultList,
		RequestFromOwner,
		GoogleConnect,
		MCPConnect,
		MCPTools,
		MCPCall,
		VaultFill,
		ShareArtifact,
	}

	defs = append(defs, DriverDefs...)
	return append(defs,

		Click,
		Fill,
		Type,
		Select,
		Check,
		Press,
		Look,
		CloseTab,
		CredentialsStore,
		CredentialsDelete,

		Compose,
	)
}

var offeringBox atomic.Bool

func OfferBox(can bool) { offeringBox.Store(can) }

func OfferingBox() bool { return offeringBox.Load() }

func offered(d Def) bool {
	switch d.Name {
	case Bash:
		return offeringBox.Load()
	}
	return true
}

func Seated(seat Seat) []model.ToolDef {
	defs := []model.ToolDef{}
	for _, d := range table {
		if d.Seats&seat == 0 || !offered(d) {
			continue
		}
		defs = append(defs, d.ToolDef())
	}
	return defs
}

// Offer names the tools that depend on the server's settings: `web` needs a search
// index, and the Google tools need a Google sign-in.
type Offer struct {
	Web         bool
	Calendar    bool
	CalendarAdd bool
	Mail        bool
	MailSend    bool
	MailDraft   bool
}

func Offered(seat Seat, offer Offer) []model.ToolDef {
	defs := []model.ToolDef{}
	for _, def := range Seated(seat) {
		switch def.Name {
		case Web:
			if !offer.Web {
				continue
			}
		case CalendarEvents:
			if !offer.Calendar {
				continue
			}
		case CalendarAdd:
			if !offer.CalendarAdd {
				continue
			}
		case MailSearch, MailRead:
			if !offer.Mail {
				continue
			}
		case MailSend:
			if !offer.MailSend {
				continue
			}
		case MailDraft:
			if !offer.MailDraft {
				continue
			}
		}
		defs = append(defs, def)
	}
	return defs
}

func Every() []model.ToolDef {
	defs := make([]model.ToolDef, 0, len(table))
	for _, d := range table {
		defs = append(defs, d.ToolDef())
	}
	return defs
}

func Carrying(flag Flag) []model.ToolDef {
	defs := []model.ToolDef{}
	for _, d := range table {
		if !d.Has(flag) {
			continue
		}
		defs = append(defs, d.ToolDef())
	}
	return defs
}

func Of(name string) (Def, bool) {
	for _, d := range table {
		if d.Name == name {
			return d, true
		}
	}
	return Def{}, false
}

func Flagged(name string, flag Flag) bool {
	d, known := Of(name)
	return known && d.Has(flag)
}

func Names(defs []model.ToolDef) []string {
	names := make([]string, 0, len(defs))
	for _, def := range defs {
		names = append(names, def.Name)
	}
	return names
}

func Seats(seat Seat, name string) bool {
	for _, d := range table {
		if d.Name == name {
			return d.Seats&seat != 0 && offered(d)
		}
	}

	return true
}
