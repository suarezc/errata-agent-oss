package graph

import (
	"encoding/json"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"errata-agent/internal/core"
	"errata-agent/internal/notify"
	"errata-agent/internal/store"
)

const (
	KindOwner    = "owner"
	KindStanding = "standing"

	KindEntry    = "entry"
	KindTask     = "task"
	KindStep     = "step"
	KindDocument = "document"
	KindSource   = "source"
	KindMemory   = "memory"
	KindMessage  = "message"
)

const (
	EdgeStepOf    = "step_of"
	EdgeWrote     = "wrote"
	EdgeReadFrom  = "read_from"
	EdgeDrawsOn   = "draws_on"
	EdgeFollows   = "follows"
	EdgeAmended   = "amended"
	EdgeInput     = "input"
	EdgeRemembers = "remembers"

	EdgeWrittenIn = "written_in"
)

const OwnerID = "owner"

const (
	sourcePrefix  = "source:"
	messagePrefix = "message:"
)

const DefaultNodeCap = 2000

const DefaultMessages = 50

const LabelChars = 90

type Options struct {
	Since time.Time

	Task string

	Messages int

	NodeCap int
}

type Node struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`

	Label string `json:"label"`

	Title string `json:"title,omitempty"`

	At string `json:"at,omitempty"`

	Task string `json:"task,omitempty"`

	Meta map[string]any `json:"meta,omitempty"`
}

type Edge struct {
	From string `json:"from"`
	To   string `json:"to"`
	Kind string `json:"kind"`
}

type Summary struct {
	Nodes     int            `json:"nodes"`
	Edges     int            `json:"edges"`
	Kinds     map[string]int `json:"kinds"`
	EdgeKinds map[string]int `json:"edgeKinds"`
	Cap       int            `json:"cap"`

	Truncated bool `json:"truncated"`
}

type Graph struct {
	Nodes   []Node  `json:"nodes"`
	Edges   []Edge  `json:"edges"`
	Summary Summary `json:"summary"`
}

type builder struct {
	store *store.Store
	nodes []Node
	edges []Edge
	seen  map[string]bool
}

func Build(s *store.Store, opts Options) (Graph, error) {
	b := &builder{store: s, seen: map[string]bool{}}
	if err := b.read(opts); err != nil {
		return Graph{}, err
	}
	return b.finish(opts), nil
}

func (b *builder) read(opts Options) error {
	b.owner()
	if err := b.standing(); err != nil {
		return err
	}
	if err := b.memories(); err != nil {
		return err
	}
	if err := b.entries(); err != nil {
		return err
	}
	if err := b.tasks(); err != nil {
		return err
	}
	if err := b.library(); err != nil {
		return err
	}
	if err := b.drawsOn(); err != nil {
		return err
	}
	if err := b.decisions(); err != nil {
		return err
	}
	return b.conversation(opts.Messages)
}

func (b *builder) owner() {
	label := "You"
	meta := map[string]any{}
	if owner, err := b.store.GetOwner(); err == nil {
		if strings.TrimSpace(owner.Name) != "" {
			label = owner.Name
		}
		meta["email"] = owner.Email
		meta["city"] = owner.City
	}
	b.add(Node{ID: OwnerID, Kind: KindOwner, Label: label, Meta: meta})
}

func (b *builder) standing() error {
	documents, err := b.store.ListStandingDocuments()
	if err != nil {
		return err
	}
	for _, d := range documents {
		b.add(Node{
			ID: d.ID, Kind: KindStanding, Label: clip(d.Title, LabelChars), Title: d.Title,
			At: d.UpdatedAt,
			Meta: map[string]any{
				"brief": d.Brief, "notes": d.Notes, "version": d.Version,
				"kind": d.Kind, "type": d.Type, "status": d.Status,
			},
		})
	}
	return nil
}

func (b *builder) memories() error {
	files, err := b.store.PreferenceFiles()
	if err != nil {
		return err
	}
	for _, file := range files {
		b.add(Node{
			ID: file.ID, Kind: KindMemory, Label: clip(file.ID, LabelChars), Title: file.Text,
			At:   file.UpdatedAt,
			Meta: map[string]any{"path": file.Path, "aliases": file.Aliases},
		})
		b.link(OwnerID, file.ID, EdgeRemembers)
	}
	return nil
}

func (b *builder) entries() error {
	entries, err := b.store.ListEntries()
	if err != nil {
		return err
	}
	for _, e := range entries {
		b.add(Node{
			ID: e.ID, Kind: KindEntry, Label: clip(e.Title, LabelChars), Title: e.Title,
			At: e.CreatedAt, Task: e.TaskID,
			Meta: map[string]any{
				"status": string(e.Status), "carrier": e.Carrier,
				"description": e.Description, "anchor": e.Anchor,
				"blockedBy": e.BlockedBy, "closedHow": e.ClosedHow,
			},
		})
		b.link(e.ID, e.TaskID, EdgeWrittenIn)
	}
	return nil
}

func (b *builder) tasks() error {
	tasks, err := b.store.ListTasks()
	if err != nil {
		return err
	}
	for _, task := range tasks {
		b.add(Node{
			ID: task.ID, Kind: KindTask, Label: clip(task.Goal, LabelChars), Title: task.Goal,
			At: task.CreatedAt, Task: task.ID,
			Meta: map[string]any{
				"status": string(task.Status), "goal": task.Goal,
			},
		})
		if err := b.steps(task); err != nil {
			return err
		}
		if err := b.artifacts(task); err != nil {
			return err
		}
	}
	return nil
}

func (b *builder) steps(task store.Task) error {
	steps, err := b.store.ListSteps(task.ID)
	if err != nil {
		return err
	}
	for _, step := range steps {
		b.add(Node{
			ID: step.ID, Kind: KindStep, Label: clip(step.Title, LabelChars), Title: step.Title,
			At: step.CreatedAt, Task: task.ID,
			Meta: map[string]any{
				"kind": string(step.Kind), "status": string(step.Status),
				"summary": step.Summary, "brief": step.Brief,
			},
		})
		b.link(step.ID, task.ID, EdgeStepOf)

		for _, input := range step.Inputs {
			b.link(input, step.ID, EdgeInput)
		}
	}
	return nil
}

func (b *builder) artifacts(task store.Task) error {
	artifacts, err := b.store.ListArtifacts(task.ID)
	if err != nil {
		return err
	}
	for _, a := range artifacts {
		if store.IsDocument(a) || a.Kind == store.KindAnswer {
			b.document(a)
		}
	}
	return nil
}

func (b *builder) library() error {
	sources, err := b.store.ListSources()
	if err != nil {
		return err
	}
	for _, a := range sources {
		b.document(a)
	}
	return nil
}

func (b *builder) document(a store.Artifact) {
	if b.seen[a.ID] {
		return
	}
	task, step := ids(a)
	b.add(Node{
		ID: a.ID, Kind: KindDocument, Label: clip(a.Title, LabelChars), Title: a.Title,
		At: a.CreatedAt, Task: task,
		Meta: map[string]any{
			"artifactKind": string(a.Kind), "step": step,
			"retrievedAt": store.RetrievedFromMeta(a.Meta),
			"chars":       len([]rune(a.Body)),
		},
	})
	if step != "" {
		b.link(step, a.ID, EdgeWrote)
	}

	for _, source := range store.SourcesFromMeta(a.Meta) {
		id := b.source(source)
		if id != "" {
			b.link(a.ID, id, EdgeReadFrom)
		}
	}
}

func (b *builder) source(s store.Source) string {
	address := strings.TrimSpace(s.URL)
	if address == "" {
		return ""
	}
	parsed, err := url.Parse(address)
	if err != nil || parsed.Host == "" {
		return ""
	}
	path := strings.TrimSuffix(parsed.Path, "/")
	id := sourcePrefix + strings.ToLower(parsed.Host) + path
	if !b.seen[id] {
		b.add(Node{
			ID: id, Kind: KindSource, Label: strings.ToLower(parsed.Host),
			Title: address,
			Meta: map[string]any{
				"url": address, "host": parsed.Host, "path": path,
				"retrieved": s.Retrieved,
			},
		})
	}
	return id
}

func (b *builder) drawsOn() error {
	documents, err := b.store.ListStandingDocuments()
	if err != nil {
		return err
	}
	for _, d := range documents {
		for _, cited := range store.CitedArtifacts(d.Notes) {
			b.link(d.ID, cited, EdgeDrawsOn)
		}
	}
	return nil
}

const eventLimit = 2000

func (b *builder) decisions() error {
	routed, err := b.store.EventsOfType(notify.EventRouted, eventLimit)
	if err != nil {
		return err
	}
	for _, event := range routed {
		follows := payloadString(event, "followsTaskId")
		if follows == "" || event.TaskID == nil {
			continue
		}
		b.link(*event.TaskID, follows, EdgeFollows)
	}
	return b.amendments()
}

func (b *builder) amendments() error {
	events, err := b.store.EventsOfType(store.EventTaskAmended, eventLimit)
	if err != nil {
		return err
	}
	inbound, err := b.store.EventsOfType(notify.EventInbound, eventLimit)
	if err != nil {
		return err
	}
	for _, event := range events {
		if event.TaskID == nil {
			continue
		}
		from := OwnerID
		if payloadString(event, "via") != "" {
			if id := lastMessageBefore(inbound, event.ID); id != "" {
				from = id
			}
		}
		b.link(from, *event.TaskID, EdgeAmended)
	}
	return nil
}

func lastMessageBefore(inbound []store.Event, id int64) string {
	for _, event := range inbound {
		if event.ID < id {
			return messageID(event.ID)
		}
	}
	return ""
}

func (b *builder) conversation(limit int) error {
	if limit == 0 {
		limit = DefaultMessages
	}
	if limit < 0 {
		return nil
	}
	events := []store.Event{}
	for _, eventType := range []string{notify.EventInbound, notify.EventOutbound} {
		found, err := b.store.EventsOfType(eventType, 2*limit)
		if err != nil {
			return err
		}
		events = append(events, b.store.WithoutDoubles(found)...)
	}
	sort.Slice(events, func(i, j int) bool { return events[i].ID < events[j].ID })
	if len(events) > limit {
		events = events[len(events)-limit:]
	}
	for _, event := range events {
		from := core.FromAgent
		if event.Type == notify.EventInbound {
			from = core.FromOwner
		}
		text := payloadString(event, "text")
		task := payloadString(event, "taskId")
		if task == "" && event.TaskID != nil {
			task = *event.TaskID
		}
		b.add(Node{
			ID: messageID(event.ID), Kind: KindMessage,
			Label: clip(text, LabelChars), Title: text, At: event.At, Task: task,
			Meta: map[string]any{"from": from, "kind": payloadString(event, "kind")},
		})
	}
	return nil
}

func (b *builder) finish(opts Options) Graph {
	nodes := b.nodes
	if !opts.Since.IsZero() {
		nodes = since(nodes, opts.Since)
	}
	if strings.TrimSpace(opts.Task) != "" {
		nodes = neighbourhood(nodes, b.edges, strings.TrimSpace(opts.Task))
	}
	ceiling := opts.NodeCap
	if ceiling <= 0 {
		ceiling = DefaultNodeCap
	}
	truncated := false
	if len(nodes) > ceiling {
		nodes, truncated = nodes[:ceiling], true
	}
	present := map[string]bool{}
	for _, node := range nodes {
		present[node.ID] = true
	}
	edges := []Edge{}
	for _, edge := range b.edges {
		if present[edge.From] && present[edge.To] {
			edges = append(edges, edge)
		}
	}
	graph := Graph{Nodes: nodes, Edges: edges, Summary: Summary{
		Nodes: len(nodes), Edges: len(edges), Cap: ceiling, Truncated: truncated,
		Kinds: map[string]int{}, EdgeKinds: map[string]int{},
	}}
	for _, node := range nodes {
		graph.Summary.Kinds[node.Kind]++
	}
	for _, edge := range edges {
		graph.Summary.EdgeKinds[edge.Kind]++
	}
	return graph
}

func since(nodes []Node, at time.Time) []Node {
	out := []Node{}
	for _, node := range nodes {
		written, ok := parseTime(node.At)
		if ok && written.Before(at) {
			continue
		}
		out = append(out, node)
	}
	return out
}

func neighbourhood(nodes []Node, edges []Edge, task string) []Node {
	kept := map[string]bool{task: true}
	for _, node := range nodes {
		if node.Task == task {
			kept[node.ID] = true
		}
	}
	near := map[string]bool{}
	for _, edge := range edges {
		if kept[edge.From] {
			near[edge.To] = true
		}
		if kept[edge.To] {
			near[edge.From] = true
		}
	}
	out := []Node{}
	for _, node := range nodes {
		if kept[node.ID] || near[node.ID] {
			out = append(out, node)
		}
	}
	return out
}

func (b *builder) add(node Node) {
	if b.seen[node.ID] {
		return
	}
	b.seen[node.ID] = true
	b.nodes = append(b.nodes, node)
}

func (b *builder) link(from, to, kind string) {
	from, to = strings.TrimSpace(from), strings.TrimSpace(to)
	if from == "" || to == "" || from == to {
		return
	}
	b.edges = append(b.edges, Edge{From: from, To: to, Kind: kind})
}

func ids(a store.Artifact) (string, string) {
	task, step := "", ""
	if a.TaskID != nil {
		task = *a.TaskID
	}
	if a.StepID != nil {
		step = *a.StepID
	}
	return task, step
}

func payloadString(event store.Event, key string) string {
	fields := map[string]any{}
	if err := json.Unmarshal(event.Payload, &fields); err != nil {
		return ""
	}
	value, _ := fields[key].(string)
	return strings.TrimSpace(value)
}

func messageID(eventID int64) string {
	return messagePrefix + strconv.FormatInt(eventID, 10)
}

func ParseTime(value string) (time.Time, bool) { return parseTime(value) }

func parseTime(value string) (time.Time, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04", "2006-01-02"} {
		if at, err := time.Parse(layout, value); err == nil {
			return at.UTC(), true
		}
	}
	return time.Time{}, false
}

func clip(text string, n int) string {
	text = strings.Join(strings.Fields(strings.TrimSpace(text)), " ")
	runes := []rune(text)
	if len(runes) <= n {
		return text
	}
	return string(runes[:n-1]) + "…"
}
