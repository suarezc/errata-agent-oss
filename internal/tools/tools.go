package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"errata-agent/internal/boxes"
	"errata-agent/internal/google"
	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

func (s *Set) Call(ctx context.Context, name string, args json.RawMessage) (string, error) {
	if len(args) > 0 {
		var object map[string]json.RawMessage
		if err := json.Unmarshal(args, &object); err != nil {
			return schema.Answer(struct {
				Status string `json:"status"`
				Reason string `json:"reason"`
				Detail string `json:"detail"`
			}{schema.StatusRefused, schema.ReasonBadArguments, err.Error()}), nil
		}
	}

	switch strings.ToLower(strings.TrimSpace(name)) {
	case schema.SearchRecord:

		return SearchRecordCall(ctx, s.Store, args), nil
	case schema.SearchTranscripts:

		return SearchTranscriptsCall(s.Store, args), nil
	case schema.CalendarEvents:

		return CalendarCall(ctx, s.Calendar, OwnerZone(s.Store), args), nil
	case schema.CalendarAdd:
		return CalendarAddCall(ctx, s.CalendarWriter, OwnerZone(s.Store), args), nil
	case schema.MailSearch:
		return MailSearchCall(ctx, s.Mail, OwnerZone(s.Store), args), nil
	case schema.MailRead:
		return MailReadCall(ctx, s.Mail, OwnerZone(s.Store), args), nil
	case schema.MailSend:
		return MailSendCall(ctx, s.MailSenders, args), nil
	case schema.MailDraft:
		return MailDraftCall(ctx, s.MailDrafters, args), nil
	case schema.Bash:

		var in schema.BashArgs
		_ = json.Unmarshal(args, &in)
		return s.BashCall(ctx, in.Command, in.TimeoutSeconds), nil
	case schema.SQL:

		var in schema.SQLArgs
		_ = json.Unmarshal(args, &in)
		return SQLCall(ctx, s.Store, in.Query), nil
	}
	argument := ""
	switch strings.ToLower(strings.TrimSpace(name)) {
	case schema.Read:
		var in schema.ReadArgs
		_ = json.Unmarshal(args, &in)
		argument = in.ID
	case schema.Open:
		var in schema.OpenArgs
		_ = json.Unmarshal(args, &in)
		argument = in.URL
	default:
		var in struct {
			Query string `json:"query"`
		}
		_ = json.Unmarshal(args, &in)
		argument = in.Query
	}
	return s.Run(ctx, name, argument)
}

// WebSearcher is a search index API behind the `web` tool.
type WebSearcher interface {
	Search(ctx context.Context, query string) (string, error)
	Name() string
}

var ErrNoWeb = errors.New("this server has no web search wired up")

var (
	errEmptyQuery  = errors.New("the web search needs something to look for")
	errNothingBack = errors.New("the web search came back empty")
)

type Offline struct{}

func (Offline) Search(context.Context, string) (string, error) { return "", ErrNoWeb }

func (Offline) Name() string { return SearchNone }

type Set struct {
	Store  *store.Store
	TaskID string

	StepID string

	HTTP *http.Client

	Web WebSearcher

	Hosted bool

	Calendar google.Calendars

	CalendarWriter *google.Calendar

	Mail google.Mailboxes

	MailSenders  google.Mailboxes
	MailDrafters google.Mailboxes

	Seat schema.Seat

	Progress StepProgress

	Shell func(ctx context.Context) (boxes.Session, boxes.Revival, error)

	// Bridge returns the prefix that lets a command reach the server, and a function
	// to call when the command returns.
	Bridge func(ctx context.Context) (string, func())
}

const NoSuchTool = "there is no tool called"

func (s *Set) Run(ctx context.Context, name, argument string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case schema.Read:
		return ReadRecord(s.Store, argument, s.Progress), nil

	case schema.LedgerList:
		return ListLedger(s.Store), nil
	case schema.WakeList:
		return ListWakes(s.Store), nil
	case schema.WorkerList:
		return ListWorkers(s.Store), nil
	case schema.StandingList:
		return ListStanding(s.Store), nil
	case schema.Open:
		return s.open(ctx, argument)
	case schema.SearchRecord:

		return SearchTheRecord(ctx, s.Store, schema.SearchRecordArgs{Query: argument}), nil
	case schema.SearchTranscripts:

		return SearchTheTranscripts(s.Store,
			schema.SearchTranscriptsArgs{Query: argument}), nil
	case schema.CalendarEvents:

		return ReadCalendar(ctx, s.Calendar, OwnerZone(s.Store),
			schema.CalendarArgs{Query: argument}), nil
	case schema.MailSearch:

		return SearchMail(ctx, s.Mail, OwnerZone(s.Store),
			schema.MailSearchArgs{Query: argument}), nil
	case schema.MailRead:
		return ReadMail(ctx, s.Mail, OwnerZone(s.Store), schema.MailReadArgs{ID: argument}), nil
	case schema.Bash:

		return s.BashCall(ctx, argument, 0), nil
	case schema.SQL:

		return SQLCall(ctx, s.Store, argument), nil
	case schema.Web:

		return s.websearch(ctx, argument), nil
	default:
		return fmt.Sprintf("%s %q — the tools are %s",
			NoSuchTool, name, list(s.names())), nil
	}
}

func (s *Set) names() []string {
	if s.Seat == 0 {
		return schema.Names(schema.Every())
	}
	return schema.Names(schema.Seated(s.Seat))
}

func list(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

type StepProgress func(stepID string) *prompts.Progress

func terms(query string) []string { return store.Terms(query) }
