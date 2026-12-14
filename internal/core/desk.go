package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"errata-agent/internal/desk"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/tools"
	"errata-agent/internal/turnlog"
)

const (
	// ByWriter marks what the writer wrote from its desk.
	ByWriter = "writer"

	DeskDir = "desk"

	DeskTurns = 120

	// SitesDir holds one file of site notes for each host, beside the clone.
	SitesDir = "sites"

	OnePagerFile = "one-pager.md"

	// ProfileFile holds the owner's profile beside the clone, one field a line.
	ProfileFile = "profile.md"

	// DeskDocEnv names the occasion's own document in every shell the desk runs.
	DeskDocEnv = "DOC"

	EventDeskOpened = "desk.opened"
	EventDeskClosed = "desk.closed"
)

// Landed is what a desk wrote back, file by file.
type Landed struct {
	Written []string  `json:"written,omitempty"`
	Created []string  `json:"created,omitempty"`
	Deleted []string  `json:"deleted,omitempty"`
	Files   []string  `json:"files,omitempty"`
	Removed []string  `json:"removed,omitempty"`
	Notes   []string  `json:"notes,omitempty"`
	Profile []string  `json:"profile,omitempty"`
	Skipped []skipped `json:"skipped,omitempty"`
	Page    bool      `json:"-"`
	rollup  store.StandingDocument
	before  int
	after   int
	kept    map[string]bool
	moved   map[string]bool
	filed   map[string]bool
}

type skipped struct {
	Path string `json:"path"`
	Why  string `json:"why"`
}

// occasion is one pass of the writer: a day or a week that has ended.
type occasion struct {
	kind   string
	title  string
	date   string
	record string
	replay bool
}

func (o occasion) path() string { return store.RollupPath(o.kind, o.title) }

func (c *Core) atDesk(ctx context.Context, occ occasion) (store.StandingDocument, error) {
	// The desk clones HEAD, so what the tree holds uncommitted is committed first.
	c.commitMemory("Before " + occ.kind + " " + occ.title)
	memory := filepath.Join(c.Store.DataDir(), store.MemoryDir)
	stamp := time.Now().UTC().Format("20060102T150405Z")
	d, err := desk.Open(memory, filepath.Join(c.Store.DataDir(), DeskDir),
		occ.kind+"-"+occ.date+"-"+stamp)
	if err != nil {
		return store.StandingDocument{}, err
	}
	d.Env = map[string]string{DeskDocEnv: desk.Mount + "/" + desk.TreeDir + "/" + occ.path()}
	if err := d.Put("record.md", occ.record); err != nil {
		return store.StandingDocument{}, err
	}
	sites, err := c.putSites(d)
	if err != nil {
		return store.StandingDocument{}, err
	}
	profile, err := c.putProfile(d)
	if err != nil {
		return store.StandingDocument{}, err
	}
	_ = c.Store.Append(EventDeskOpened, store.EventIDs{}, map[string]any{
		"kind": occ.kind, "for": occ.title, "root": d.Root, "base": d.Base,
	})
	caller := &runner.Caller{
		Store: c.Store, Models: c.Models, LogPath: turnlog.ChannelPath(WriterLog),
		LogSeat: turnlog.SeatWriter,
		Input:   map[string]any{"by": ByWriter, "kind": occ.kind, "for": occ.title},
		Effort:  model.EffortFor(model.SeatWriter),
	}
	var landed *Landed
	talkAtDesk(ctx, d, caller, prompts.WriterDeskSystem(), c.deskBrief(occ),
		func() (string, runner.Done) {
			landed = c.landDesk(d, occ, sites)
			c.landProfile(landed, d, profile, occ.replay)
			raw, _ := json.Marshal(landed)
			return string(raw), runner.Stop
		},
		func(err error) {
			_ = c.Store.Append(EventDeskClosed, store.EventIDs{}, map[string]any{
				"kind": occ.kind, "for": occ.title, "why": err.Error(),
			})
		})
	if landed == nil {
		return store.StandingDocument{}, errors.New("the writer ended the " + occ.kind +
			" pass without done")
	}
	_ = c.Store.Append(EventDeskClosed, store.EventIDs{}, map[string]any{
		"kind": occ.kind, "for": occ.title, "written": len(landed.Written),
		"created": len(landed.Created), "deleted": len(landed.Deleted),
		"files": len(landed.Files), "removed": len(landed.Removed), "notes": len(landed.Notes),
		"profile": landed.Profile, "skipped": landed.Skipped, "log": d.Log(),
	})
	if landed.rollup.ID == "" {
		return store.StandingDocument{}, errors.New("the writer wrote no " + occ.kind +
			" document")
	}
	if len(landed.Files) > 0 || len(landed.Removed) > 0 {
		_ = c.Store.Append(EventPreferencesTended, store.EventIDs{}, map[string]any{
			"for": occ.title, "before": landed.before, "after": landed.after,
			"files": len(landed.Files), "removed": len(landed.Removed), "by": ByWriter,
		})
	}
	_ = c.Store.Append(EventRolledUp, store.EventIDs{StandingID: landed.rollup.ID},
		map[string]any{
			"kind": occ.kind, "for": occ.title, "id": landed.rollup.ID,
			"version": landed.rollup.Version, "render": DayRenderVersion,
			"chars": len([]rune(landed.rollup.Notes)), "onePager": len([]rune(c.OnePager())),
			"by": ByWriter,
		})
	return landed.rollup, nil
}

// talkAtDesk runs the writer's conversation at d until done stops it, a call
// fails, or DeskTurns pass.
func talkAtDesk(ctx context.Context, d *desk.Desk, caller *runner.Caller, system, brief string,
	done func() (string, runner.Done), failed func(err error)) {
	conv := &runner.Conversation{
		Caller: caller, Seat: model.SeatWriter, System: system,
		Tools: []model.ToolDef{schema.DeskBashTool.ToolDef(), schema.DeskDoneTool.ToolDef()},
		Items: []model.Item{model.UserItem(brief)},
		Before: func(ctx context.Context, turn int) runner.Done {
			return runner.Done(turn >= DeskTurns || ctx.Err() != nil)
		},
		OnCall: func(ctx context.Context, call model.FunctionCall) (runner.Answer, runner.Done) {
			started := time.Now()
			switch call.Name {
			case schema.DeskBash:
				var in schema.BashArgs
				_ = json.Unmarshal(call.Arguments, &in)
				out := deskRun(ctx, d, in)
				caller.Tool(store.EventIDs{}, call.Name, string(call.Arguments), out,
					time.Since(started))
				return runner.Answer{Output: out}, runner.Go
			case schema.DeskDone:
				out, stop := done()
				caller.Tool(store.EventIDs{}, call.Name, string(call.Arguments), out,
					time.Since(started))
				return runner.Answer{Output: out}, stop
			}
			out := fmt.Sprintf(`{"error":"the tools are %s and %s"}`, schema.DeskBash,
				schema.DeskDone)
			return runner.Answer{Output: out}, runner.Go
		},
		OnText: func(ctx context.Context, out model.ModelOutput) runner.Done { return runner.Stop },
		OnCallFailed: func(ctx context.Context, err error) runner.Done {
			failed(err)
			return runner.Stop
		},
	}
	conv.Run(ctx)
}

func deskRun(ctx context.Context, d *desk.Desk, in schema.BashArgs) string {
	if strings.TrimSpace(in.Command) == "" {
		return `{"error":"no command was given"}`
	}
	result, err := d.Run(ctx, in.Command, time.Duration(in.TimeoutSeconds)*time.Second)
	if err != nil {
		raw, _ := json.Marshal(map[string]string{"error": err.Error()})
		return string(raw)
	}
	raw, _ := json.Marshal(result)
	return string(raw)
}

func (c *Core) deskBrief(occ occasion) string {
	var b strings.Builder
	switch occ.kind {
	case store.KindWeek:
		fmt.Fprintf(&b, "The owner's week ending %s has ended in their own timezone.\n\n",
			occ.date)
		fmt.Fprintf(&b, "Its days are in /desk/record.md. Its own document goes in "+
			"/desk/memory/%s.\n", occ.path())
	default:
		fmt.Fprintf(&b, "The owner's day %s has ended in their own timezone.\n\n", occ.date)
		fmt.Fprintf(&b, "Its record is /desk/record.md. Its own document goes in "+
			"/desk/memory/%s.\n", occ.path())
	}
	if occ.replay {
		b.WriteString("\nThis record ends before the latest day, so what it shows about " +
			"where things stand now is out of date. one-pager.md stays as it is.\n")
	}
	lines := []string{}
	for id, dates := range c.handEditMarks() {
		if where := c.Store.StandingPath(id); where != "" {
			lines = append(lines, fmt.Sprintf("- %s (%s)", where, strings.Join(dates, ", ")))
		}
	}
	if len(lines) > 0 {
		sort.Strings(lines)
		b.WriteString("\nThese files hold text the owner wrote into them by hand, on the " +
			"dates shown:\n" + strings.Join(lines, "\n") + "\n")
	}
	return b.String()
}

func (c *Core) landDesk(d *desk.Desk, occ occasion, sites map[string]map[string]bool) *Landed {
	out := &Landed{}
	if files, err := c.Store.PreferenceFiles(); err == nil {
		out.before = len(files)
	}
	changes, err := d.Changes()
	if err != nil {
		out.Skipped = append(out.Skipped, skipped{Path: d.Root, Why: err.Error()})
		return out
	}
	// A file moved to another path is a deletion and an addition with one id;
	// the deletions go first, and an id that is still in the tree is not deleted.
	sort.SliceStable(changes, func(i, j int) bool { return changes[i].Gone && !changes[j].Gone })
	out.kept, out.moved, out.filed = map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, change := range changes {
		if strings.HasPrefix(change.Path, store.PreferencesDir+"/") {
			if !change.Gone {
				out.filed[store.ParsePreferenceFile(change.Text).ID] = true
			}
			continue
		}
		if change.Gone {
			if was, ok := store.ParseDocument(change.Was); ok {
				out.moved[was.ID] = true
			}
		} else if file, ok := store.ParseDocument(change.Text); ok {
			out.kept[file.ID] = true
		}
	}
	for _, change := range changes {
		switch {
		case change.Path == store.ReadmeFile || !strings.HasSuffix(change.Path, ".md"):
			out.skip(change.Path, "the tree keeps only Markdown files, and README.md is "+
				"written by the server")
		case strings.HasPrefix(change.Path, store.PreferencesDir+"/"):
			c.landPreference(out, occ.title, change)
		case change.Path == occ.path():
			c.landRollup(out, occ, change)
		case change.Path == OnePagerFile:
			c.landOnePager(out, change, occ.replay)
		case strings.HasPrefix(change.Path, "timeline/"):
			out.skip(change.Path, "the other days and the weeks stay as they are")
		default:
			c.landDocument(out, change, occ.replay)
		}
	}
	if out.rollup.ID == "" {
		// A pass that leaves an existing day or week as it was keeps that document.
		if _, err := os.Stat(filepath.Join(d.Root, desk.TreeDir, occ.path())); err == nil {
			if existing, err := c.Store.StandingByTitle(occ.kind, occ.title); err == nil {
				out.rollup = existing
			}
		}
	}
	c.landSites(out, d, sites)
	if files, err := c.Store.PreferenceFiles(); err == nil {
		out.after = len(files)
	}
	return out
}

func (l *Landed) skip(path, why string) {
	l.Skipped = append(l.Skipped, skipped{Path: path, Why: why})
}

func (c *Core) landPreference(out *Landed, date string, change desk.Change) {
	rel := strings.TrimPrefix(change.Path, store.PreferencesDir+"/")
	idOf := func(raw string) string {
		if id := store.ParsePreferenceFile(raw).ID; id != "" {
			return id
		}
		return strings.TrimSuffix(strings.ReplaceAll(rel, "/", "-"), ".md")
	}
	if change.Gone {
		id := idOf(change.Was)
		file := store.PreferenceFile{ID: id, Path: rel}
		if _, err := c.Store.RemovePreferenceFile(file); err != nil {
			out.skip(change.Path, err.Error())
			return
		}
		if out.filed[id] {
			return
		}
		_ = c.Store.Append(EventPreferenceRemoved, store.EventIDs{}, map[string]any{
			"for": date, "by": ByWriter, "id": id, "path": change.Path, "text": change.Was,
		})
		out.Removed = append(out.Removed, id)
		return
	}
	file := store.ParsePreferenceFile(change.Text)
	file.ID = idOf(change.Text)
	if !store.ValidPreferenceID(file.ID) {
		out.skip(change.Path, fmt.Sprintf("%q is not a preference file id: lowercase words "+
			"joined by hyphens", file.ID))
		return
	}
	written, raws, err := c.Store.WritePreferenceFiles([]store.PreferenceFile{file})
	if err != nil && len(written) == 0 {
		out.skip(change.Path, err.Error())
		return
	}
	_ = c.Store.Append(EventPreferenceFiled, store.EventIDs{}, map[string]any{
		"for": date, "by": ByWriter, "id": file.ID,
		"path": store.PreferencesDir + "/" + written[0].Path, "text": raws[0], "was": change.Was,
	})
	out.Files = append(out.Files, file.ID)
}

func (c *Core) landRollup(out *Landed, occ occasion, change desk.Change) {
	if change.Gone {
		out.skip(change.Path, "the "+occ.kind+"'s own document stays")
		return
	}
	written, err := c.writeRollupDocument(occ.kind, occ.title, bodyOf(change.Text), ByWriter)
	if err != nil {
		out.skip(change.Path, err.Error())
		return
	}
	out.rollup = written
}

// bodyOf is a file's text below its frontmatter.
func bodyOf(raw string) string {
	if d, ok := store.ParseDocument(raw); ok {
		return d.Notes
	}
	if rest, found := strings.CutPrefix(raw, "---\n"); found {
		if _, body, closed := strings.Cut(rest, "\n---\n"); closed {
			return strings.TrimSpace(body)
		}
	}
	return strings.TrimSpace(raw)
}

func (c *Core) landDocument(out *Landed, change desk.Change, replay bool) {
	if change.Gone {
		was, ok := store.ParseDocument(change.Was)
		if !ok || out.kept[was.ID] {
			return
		}
		deleted, raw, where, err := c.Store.DeleteStandingDocument(was.ID)
		if err != nil {
			out.skip(change.Path, err.Error())
			return
		}
		_ = c.Store.Append(EventStandingDeleted, store.EventIDs{}, map[string]any{
			"id": deleted.ID, "title": deleted.Title, "path": where, "by": ByWriter,
			"text": raw,
		})
		out.Deleted = append(out.Deleted, deleted.ID)
		return
	}
	file, ok := store.ParseDocument(change.Text)
	if ok && (change.Was != "" || out.moved[file.ID]) {
		row, err := c.Store.GetStandingDocument(file.ID)
		if err != nil {
			out.skip(change.Path, "no document has the id "+file.ID)
			return
		}
		c.updateFromFile(out, change.Path, row, file)
		return
	}
	c.createFromFile(out, change)
}

func (c *Core) landOnePager(out *Landed, change desk.Change, replay bool) {
	switch {
	case change.Gone:
		out.skip(change.Path, "the one-pager stays")
	case replay:
		out.skip(change.Path, "the record ends before the latest day")
	case bodyOf(change.Text) == "":
		out.skip(change.Path, "the one-pager is never empty")
	default:
		c.storeOnePager(store.EventIDs{}, ByWriter, bodyOf(change.Text))
		out.Written, out.Page = append(out.Written, change.Path), true
	}
}

func (c *Core) updateFromFile(out *Landed, at string, row, file store.StandingDocument) {
	update := store.StandingUpdate{Title: &file.Title, Aliases: &file.Aliases, Type: &file.Type}
	if file.Notes != "" {
		update.Notes = &file.Notes
	}
	if row.ID != store.OwnerID && store.SubjectKind(row.Kind) {
		if store.SubjectKind(file.Kind) {
			update.Kind = &file.Kind
		}
		if store.ValidStatus(file.Status) {
			update.Status = &file.Status
		}
	}
	if file.Title == "" {
		update.Title = nil
	}
	err := c.Store.Tx(func(tx *store.Store) error {
		document, changed, err := tx.UpdateStandingDocument(row.ID, update)
		if err != nil || len(changed) == 0 {
			return err
		}
		return standingVersion(tx, document, "", ByWriter, changed)
	})
	if err != nil {
		out.skip(at, err.Error())
		return
	}
	out.Written = append(out.Written, at)
}

func (c *Core) createFromFile(out *Landed, change desk.Change) {
	in := newDocument(change.Path, change.Text)
	if in.Title == "" {
		out.skip(change.Path, "a new document needs a title: a `title:` line in its "+
			"frontmatter or a `# ` heading")
		return
	}
	err := c.Store.Tx(func(tx *store.Store) error {
		document, err := tx.CreateStandingDocument(in)
		if err != nil {
			return err
		}
		if err := tx.Append(EventStandingCreated, store.EventIDs{StandingID: document.ID},
			map[string]any{
				"id": document.ID, "title": document.Title, "by": ByWriter,
				"kind": document.Kind, "type": document.Type, "status": document.Status,
			}); err != nil {
			return err
		}
		out.Created = append(out.Created, document.ID+" "+change.Path)
		return standingVersion(tx, document, "", ByWriter, []string{"notes"})
	})
	if err != nil {
		out.skip(change.Path, err.Error())
		return
	}
}

// newDocument reads a file the writer started. Its id, if it wrote one, is
// not used: the row gets a fresh id.
func newDocument(at, raw string) store.StandingInput {
	in := store.StandingInput{Kind: kindOfDir(at)}
	body := raw
	if rest, found := strings.CutPrefix(raw, "---\n"); found {
		if head, tail, closed := strings.Cut(rest, "\n---\n"); closed {
			if d, ok := store.ParseDocument("---\nid: new\n" + head + "\n---\n" + tail); ok {
				in.Title, in.Type, in.Status, in.Notes = d.Title, d.Type, d.Status, d.Notes
				in.Brief = d.Brief
				for _, alias := range d.Aliases {
					if alias != "new" {
						in.Aliases = append(in.Aliases, alias)
					}
				}
				if store.SubjectKind(d.Kind) {
					in.Kind = d.Kind
				}
				if in.Title == "" {
					in.Title, in.Notes = headingOf(in.Notes)
				}
				return in
			}
			body = tail
		}
	}
	in.Title, in.Notes = headingOf(body)
	return in
}

func headingOf(body string) (string, string) {
	body = strings.TrimSpace(body)
	heading, rest, _ := strings.Cut(body, "\n")
	if !strings.HasPrefix(heading, "# ") {
		return "", body
	}
	return strings.TrimSpace(strings.TrimPrefix(heading, "# ")), strings.TrimSpace(rest)
}

func kindOfDir(at string) string {
	switch path.Dir(at) {
	case "entities/people":
		return store.KindPerson
	case "entities/orgs":
		return store.KindOrganization
	case "entities/projects":
		return store.KindProject
	case "knowledge/facts":
		return store.KindFact
	}
	return store.KindWorkstream
}

// putSites writes each host's site notes into the desk, one file per host,
// and returns the paragraphs each file starts with.
func (c *Core) putSites(d *desk.Desk) (map[string]map[string]bool, error) {
	notes, err := c.Store.AllNotes()
	if err != nil {
		return nil, err
	}
	byHost := map[string][]string{}
	hosts := []string{}
	for _, note := range notes {
		if _, seen := byHost[note.Host]; !seen {
			hosts = append(hosts, note.Host)
		}
		byHost[note.Host] = append(byHost[note.Host], fmt.Sprintf("**%s, %s.** %s",
			note.TaskType, note.Outcome, strings.TrimSpace(note.Body)))
	}
	base := map[string]map[string]bool{}
	if err := os.MkdirAll(filepath.Join(d.Root, SitesDir), 0o700); err != nil {
		return nil, err
	}
	for _, host := range hosts {
		base[host] = map[string]bool{}
		for _, paragraph := range byHost[host] {
			base[host][paragraph] = true
		}
		if err := d.Put(SitesDir+"/"+host+".md",
			strings.Join(byHost[host], "\n\n")+"\n"); err != nil {
			return nil, err
		}
	}
	return base, nil
}

var noteLead = regexp.MustCompile(`(?s)^\*\*([^,*]+),\s*([^*]+?)\.\*\*\s*(.*)$`)

// landSites writes each paragraph the writer added to a site file as a new
// note on that host. Notes are kept as they were written; an edited or deleted
// paragraph changes nothing.
func (c *Core) landSites(out *Landed, d *desk.Desk, base map[string]map[string]bool) {
	files, err := filepath.Glob(filepath.Join(d.Root, SitesDir, "*.md"))
	if err != nil {
		return
	}
	sort.Strings(files)
	for _, file := range files {
		host := strings.TrimSuffix(filepath.Base(file), ".md")
		raw, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		for _, paragraph := range strings.Split(string(raw), "\n\n") {
			paragraph = strings.TrimSpace(paragraph)
			if paragraph == "" || base[host][paragraph] {
				continue
			}
			in := store.NoteInput{Host: host, Body: paragraph, By: store.NoteByWriter}
			if lead := noteLead.FindStringSubmatch(paragraph); lead != nil {
				in.TaskType, in.Outcome, in.Body = lead[1], lead[2], lead[3]
			}
			written, err := c.Store.WriteNote(in)
			if err != nil {
				out.skip(SitesDir+"/"+host+".md", err.Error())
				continue
			}
			_ = c.Store.Append(tools.EventSiteNoted, store.EventIDs{}, map[string]any{
				"host": written.Host, "taskType": written.TaskType,
				"outcome": written.Outcome, "by": written.By, "seen": written.Seen,
			})
			out.Notes = append(out.Notes, written.Host)
		}
	}
}

// putProfile writes the owner's profile into the desk as `field: value`
// lines and returns the values it wrote.
func (c *Core) putProfile(d *desk.Desk) (map[string]string, error) {
	owner, err := c.Store.GetOwner()
	if err != nil {
		return nil, err
	}
	values := map[string]string{}
	var b strings.Builder
	for _, field := range store.OwnerFields {
		if field.Name == "notes" {
			continue
		}
		values[field.Name] = *field.Value(&owner)
		fmt.Fprintf(&b, "%s: %s\n", field.Name, values[field.Name])
	}
	return values, d.Put(ProfileFile, b.String())
}

// landProfile sets each field whose line the writer changed.
func (c *Core) landProfile(out *Landed, d *desk.Desk, base map[string]string, replay bool) {
	raw, err := os.ReadFile(filepath.Join(d.Root, ProfileFile))
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(raw), "\n") {
		name, value, found := strings.Cut(line, ":")
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		if !found || name == "" {
			continue
		}
		was, known := base[name]
		switch {
		case !known:
			out.skip(ProfileFile, fmt.Sprintf("%q is not a field of the profile", name))
		case value == was:
		case replay:
			out.skip(ProfileFile, "the record ends before the latest day")
			return
		default:
			if _, err := c.SetOwnerField(name, value); err != nil {
				out.skip(ProfileFile, err.Error())
				continue
			}
			out.Profile = append(out.Profile, name)
		}
	}
}
