package store

import (
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"text/template"
	"time"
	"unicode"
)

const (
	EventMemoryCommitFailed = "memory.commit_failed"

	EventMemoryMigrated = "memory.migrated"

	EventMemoryMigrationFailed = "memory.migration_failed"

	EventStandingHandEdited = "standing.hand_edited"
)

const MigrationMessage = "The migration"

const RecoveryMessage = "Files written and not committed, committed at open"

const OwnerFile = "entities/people/user.md"

const ReadmeFile = "README.md"

const (
	briefHeading = "## Brief"
	notesHeading = "## Notes"
)

const slugChars = 80

//go:embed memory_readme.tmpl
var readmeText string

var readme = template.Must(template.New("readme").Parse(readmeText))

type memoryTree struct {
	mu sync.Mutex

	pending map[string]*claim

	where map[string]string
}

type claim struct{ _ byte }

func newMemoryTree() *memoryTree {
	return &memoryTree{pending: map[string]*claim{}}
}

func (s *Store) holdTree() (*Store, func()) {
	if s.tree == nil || s.treeHeld {
		return s, func() {}
	}
	s.tree.mu.Lock()
	held := *s
	held.treeHeld = true
	return &held, s.tree.mu.Unlock
}

func (s *Store) Apart() *Store {
	clone := *s
	clone.apart = &claim{}
	return &clone
}

func Filed(d StandingDocument) bool {
	return d.Kind != KindPreferences
}

func (s *Store) treeOn() bool {
	return s.tree != nil && s.OwnsMemory() == nil
}

func documentPlace(d StandingDocument) (string, string) {
	if d.ID == OwnerID {
		return "entities/people", "user"
	}
	switch d.Kind {
	case KindOnePager:
		return "", "one-pager"
	case KindDay:
		return "timeline/daily", slugOf(d.Title)
	case KindWeek:
		return "timeline/weekly", weekName(d.Title)
	case KindPerson:
		return "entities/people", slugOf(d.Title)
	case KindOrganization:
		return "entities/orgs", slugOf(d.Title)
	case KindProject:
		return "entities/projects", slugOf(d.Title)
	case KindFact:
		return "knowledge/facts", slugOf(d.Title)
	}
	return "workstreams", slugOf(d.Title)
}

// RollupPath is where the tree keeps the day or the week of that title.
func RollupPath(kind, title string) string {
	dir, name := documentPlace(StandingDocument{Kind: kind, Title: title})
	return dir + "/" + name + ".md"
}

func slugOf(title string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(title) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			dash = false
			continue
		}
		if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	slug := []rune(strings.Trim(b.String(), "-"))
	if len(slug) > slugChars {
		slug = slug[:slugChars]
	}
	if out := strings.Trim(string(slug), "-"); out != "" {
		return out
	}
	return "untitled"
}

func weekName(title string) string {
	date := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(title), "Week ending"))
	if at, err := time.Parse("2006-01-02", date); err == nil {
		year, week := at.ISOWeek()
		return fmt.Sprintf("%04d-W%02d", year, week)
	}
	return slugOf(title)
}

func idTail(id string) string {
	id = strings.ToLower(strings.TrimSpace(id))
	if len(id) > 6 {
		return id[len(id)-6:]
	}
	return id
}

func placeJoin(dir, name string) string {
	if dir == "" {
		return name + ".md"
	}
	return dir + "/" + name + ".md"
}

func fileAliases(d StandingDocument) []string {
	if d.ID != OwnerID {
		return d.Aliases
	}
	out := []string{OwnerLink}
	for _, alias := range d.Aliases {
		if alias != OwnerLink {
			out = append(out, alias)
		}
	}
	return out
}

func rowAliases(id string, aliases []string) []string {
	if id != OwnerID {
		return dedupe(aliases)
	}
	out := []string{}
	for _, alias := range dedupe(aliases) {
		if alias != OwnerLink {
			out = append(out, alias)
		}
	}
	return out
}

func yamlScalar(value string) string {
	if plainWord.MatchString(value) {
		return value
	}
	return strconv.Quote(value)
}

func readScalar(value string) string {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, `"`) {
		if unquoted, err := strconv.Unquote(value); err == nil {
			return unquoted
		}
	}
	return value
}

func RenderDocument(d StandingDocument) string {
	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString("id: " + d.ID + "\n")
	kind := strings.TrimSpace(d.Kind)
	if kind != "" {
		b.WriteString("kind: " + yamlScalar(kind) + "\n")
	}
	if typ := strings.TrimSpace(d.Type); typ != "" {
		b.WriteString("type: " + yamlScalar(typ) + "\n")
	}
	if SubjectKind(kind) {
		status := d.Status
		if !ValidStatus(status) {
			status = StatusActive
		}
		b.WriteString("status: " + status + "\n")
	}
	b.WriteString("title: " + yamlScalar(strings.TrimSpace(d.Title)) + "\n")
	b.WriteString("aliases: [" + strings.Join(yamlWords(fileAliases(d)), ", ") + "]\n")
	fmt.Fprintf(&b, "version: %d\n", d.Version)
	b.WriteString("updated: " + d.UpdatedAt + "\n")
	b.WriteString("---\n")
	brief, notes := strings.TrimSpace(d.Brief), strings.TrimSpace(d.Notes)
	if brief != "" || firstLine(notes) == briefHeading {
		b.WriteString("\n" + briefHeading + "\n\n")
		if brief != "" {
			b.WriteString(brief + "\n\n")
		}
		b.WriteString(notesHeading + "\n")
	}
	if notes != "" {
		b.WriteString("\n" + notes + "\n")
	}
	return b.String()
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(text, "\n")
	return strings.TrimSpace(line)
}

func ParseDocument(raw string) (StandingDocument, bool) {
	d, _, ok := parseDocument(raw)
	return d, ok
}

func parseDocument(raw string) (StandingDocument, bool, bool) {
	d, kinded, ok := readDocument(raw)
	if ok && !kinded {
		d.Kind, d.Type = d.Type, ""
	}
	return d, ok && !kinded, ok
}

func readDocument(raw string) (StandingDocument, bool, bool) {
	kinded := false
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	d := StandingDocument{Aliases: []string{}}
	rest, found := strings.CutPrefix(raw, "---\n")
	if !found {
		return d, false, false
	}
	head, body, closed := strings.Cut(rest, "\n---\n")
	if !closed {
		head, closed = strings.CutSuffix(rest, "\n---")
		body = ""
		if !closed {
			return d, false, false
		}
	}
	for _, line := range strings.Split(head, "\n") {
		key, value, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		switch strings.TrimSpace(key) {
		case "id":
			d.ID = strings.TrimSpace(value)
		case "kind":
			d.Kind, kinded = readScalar(value), true
		case "type":
			d.Type = readScalar(value)
		case "status":
			d.Status = readScalar(value)
		case "title":
			d.Title = readScalar(value)
		case "aliases":
			d.Aliases = flowList(value)
		case "version":
			d.Version, _ = strconv.Atoi(strings.TrimSpace(value))
		case "updated":
			d.UpdatedAt = strings.TrimSpace(value)
		}
	}
	if d.ID == "" {
		return d, false, false
	}
	d.Title = strings.TrimSpace(d.Title)
	d.Aliases = rowAliases(d.ID, d.Aliases)
	body = strings.TrimLeft(body, "\n")
	if after, found := strings.CutPrefix(body, briefHeading+"\n"); found {
		after = "\n" + after + "\n"
		if brief, notes, split := strings.Cut(after, "\n"+notesHeading+"\n"); split {
			d.Brief, d.Notes = strings.TrimSpace(brief), strings.TrimSpace(notes)
			return d, kinded, true
		}
		d.Brief = strings.TrimSpace(after)
		return d, kinded, true
	}
	d.Notes = strings.TrimSpace(body)
	return d, kinded, true
}

func unixText(text string) string {
	return strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
}

func contentDiffers(row, file StandingDocument) []string {
	fields := []string{}
	if unixText(row.Title) != file.Title {
		fields = append(fields, "title")
	}
	if unixText(row.Brief) != file.Brief {
		fields = append(fields, "brief")
	}
	if unixText(row.Notes) != file.Notes {
		fields = append(fields, "notes")
	}
	if strings.Join(rowAliases(row.ID, row.Aliases), "\x00") !=
		strings.Join(file.Aliases, "\x00") {
		fields = append(fields, "aliases")
	}
	if SubjectKind(file.Kind) && SubjectKind(row.Kind) && file.Kind != row.Kind {
		fields = append(fields, "kind")
	}
	if ValidStatus(file.Status) && SubjectKind(row.Kind) && file.Status != row.Status {
		fields = append(fields, "status")
	}
	return fields
}

type treeFile struct {
	path   string
	raw    string
	doc    StandingDocument
	legacy bool
}

func (s *Store) scanTree() ([]treeFile, error) {
	root := s.memoryRoot()
	out := []treeFile{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			if path == root && errors.Is(err, fs.ErrNotExist) {
				return fs.SkipAll
			}
			if entry != nil && entry.IsDir() && path != root {
				return fs.SkipDir
			}
			if path == root {
				return err
			}
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if entry.IsDir() {
			if rel == ".git" || rel == PreferencesDir {
				return fs.SkipDir
			}
			return nil
		}
		if rel == ReadmeFile || !strings.HasSuffix(rel, ".md") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		doc, legacy, ok := parseDocument(string(raw))
		if !ok {
			return nil
		}
		out = append(out, treeFile{path: rel, raw: string(raw), doc: doc, legacy: legacy})
		return nil
	})
	return out, err
}

func (s *Store) treeIndex() (map[string]string, error) {
	if s.tree.where != nil {
		return s.tree.where, nil
	}
	files, err := s.scanTree()
	if err != nil {
		return nil, err
	}
	where := map[string]string{}
	for _, file := range files {
		if _, taken := where[file.doc.ID]; !taken {
			where[file.doc.ID] = file.path
		}
	}
	s.tree.where = where
	return where, nil
}

func (s *Store) occupied(path, id string, where map[string]string) bool {
	if path == OwnerFile && id != OwnerID {
		return true
	}
	for other, held := range where {
		if held == path {
			return other != id
		}
	}
	_, err := os.Stat(filepath.Join(s.memoryRoot(), filepath.FromSlash(path)))
	return err == nil
}

func (s *Store) choosePath(d StandingDocument, current string, where map[string]string) string {
	dir, name := documentPlace(d)
	plain := placeJoin(dir, name)
	suffixed := placeJoin(dir, name+"-"+idTail(d.ID))
	if current == plain || current == suffixed {
		return current
	}
	for _, path := range []string{plain, suffixed} {
		if !s.occupied(path, d.ID, where) {
			return path
		}
	}
	return placeJoin(dir, name+"-"+strings.ToLower(d.ID))
}

func writeAtomic(where, text string) error {
	if err := os.MkdirAll(filepath.Dir(where), 0o700); err != nil {
		return err
	}
	scratch := where + ".writing"
	if err := os.WriteFile(scratch, []byte(text), 0o600); err != nil {
		_ = os.Remove(scratch)
		return err
	}
	if err := os.Rename(scratch, where); err != nil {
		_ = os.Remove(scratch)
		return err
	}
	return nil
}

type undoFile struct {
	path string
	raw  []byte
	held bool
}

func (s *Store) keep(path string) undoFile {
	raw, err := os.ReadFile(filepath.Join(s.memoryRoot(), filepath.FromSlash(path)))
	return undoFile{path: path, raw: raw, held: err == nil}
}

func (s *Store) restore(files []undoFile, id, was string) {
	for _, file := range files {
		where := filepath.Join(s.memoryRoot(), filepath.FromSlash(file.path))
		if file.held {
			_ = writeAtomic(where, string(file.raw))
			continue
		}
		_ = os.Remove(where)
	}
	s.tree.where = nil
}

func (s *Store) dropEmpty(file string) {
	for dir := path.Dir(file); dir != "." && dir != "/"; dir = path.Dir(dir) {
		if os.Remove(filepath.Join(s.memoryRoot(), filepath.FromSlash(dir))) != nil {
			return
		}
	}
}

func (s *Store) placeFile(d StandingDocument) (StandingDocument, func(), error) {
	where, err := s.treeIndex()
	if err != nil {
		return d, nil, err
	}
	current := where[d.ID]
	root := s.memoryRoot()
	if !Filed(d) {
		if current == "" {
			return d, func() {}, nil
		}
		kept := []undoFile{s.keep(current)}
		if err := os.Remove(filepath.Join(root, filepath.FromSlash(current))); err != nil &&
			!errors.Is(err, fs.ErrNotExist) {
			return d, nil, err
		}
		s.dropEmpty(current)
		delete(where, d.ID)
		s.tree.pending[current] = s.apart
		return d, func() { s.restore(kept, d.ID, current) }, nil
	}
	path := s.choosePath(d, current, where)
	kept := []undoFile{s.keep(path)}
	if current != "" && current != path {
		kept = append(kept, s.keep(current))
	}
	text := RenderDocument(d)
	if err := writeAtomic(filepath.Join(root, filepath.FromSlash(path)), text); err != nil {
		return d, nil, err
	}
	if current != "" && current != path {
		_ = os.Remove(filepath.Join(root, filepath.FromSlash(current)))
		s.dropEmpty(current)
		s.tree.pending[current] = s.apart
	}
	where[d.ID] = path
	s.tree.pending[path] = s.apart
	back, _ := ParseDocument(text)
	d.Title, d.Brief, d.Notes = back.Title, back.Brief, back.Notes
	d.Aliases, d.Type = back.Aliases, back.Type
	return d, func() { s.restore(kept, d.ID, current) }, nil
}

func (s *Store) throughFile(d StandingDocument,
	row func(StandingDocument) error) (StandingDocument, error) {

	if s.treeOn() {
		held, release := s.holdTree()
		defer release()
		held.recordOverwrite(d.ID)
		placed, undo, err := held.placeFile(d)
		if err != nil {
			return StandingDocument{}, err
		}
		if err := row(placed); err != nil {
			undo()
			return StandingDocument{}, err
		}
		held.onRollback(undo)
		return placed, held.indexStanding(placed)
	}
	if err := row(d); err != nil {
		return StandingDocument{}, err
	}
	return d, s.indexStanding(d)
}

func (s *Store) StandingPath(id string) string {
	if !s.treeOn() {
		return ""
	}
	s, release := s.holdTree()
	defer release()
	where, err := s.treeIndex()
	if err != nil {
		return ""
	}
	return where[strings.TrimSpace(id)]
}

func (s *Store) notePending(path string) {
	if s.tree == nil {
		return
	}
	s, release := s.holdTree()
	defer release()
	s.tree.pending[path] = s.apart
}

func (s *Store) takePending() []string {
	out := []string{}
	for path, owner := range s.tree.pending {
		if owner != s.apart {
			continue
		}
		out = append(out, path)
		delete(s.tree.pending, path)
	}
	sort.Strings(out)
	return out
}

func (s *Store) CommitMemory(message string) error {
	if s.tree == nil {
		return nil
	}
	s, release := s.holdTree()
	defer release()
	return s.commitPaths(message, s.takePending())
}

func (s *Store) commitNoting(message string, paths []string) {
	if err := s.commitPaths(message, paths); err != nil {
		_ = s.Append(EventMemoryCommitFailed, EventIDs{}, map[string]any{
			"message": message, "why": err.Error(),
		})
	}
}

func (s *Store) commitPaths(message string, paths []string) error {
	root := s.memoryRoot()
	if _, err := os.Stat(root); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if len(paths) == 0 {
		return nil
	}
	if _, err := os.Stat(filepath.Join(root, ".git")); errors.Is(err, fs.ErrNotExist) {
		if _, err := git(root, "init", "-q"); err != nil {
			return err
		}
	}
	if err := s.writeReadme(); err == nil {
		paths = append(paths, ReadmeFile)
	}
	present, gone := []string{}, []string{}
	for _, path := range paths {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(path))); err == nil {
			present = append(present, path)
			continue
		}
		gone = append(gone, path)
	}
	if len(present) > 0 {
		if _, err := git(root, append([]string{"add", "--"}, present...)...); err != nil {
			return err
		}
	}
	if len(gone) > 0 {
		if _, err := git(root, append([]string{"rm", "--cached", "-q", "--ignore-unmatch",
			"--"}, gone...)...); err != nil {
			return err
		}
	}
	staged, err := git(root, "diff", "--cached", "--name-only")
	if err != nil {
		return err
	}
	if strings.TrimSpace(staged) == "" {
		return nil
	}
	_, err = git(root, "commit", "-q", "-m", message)
	return err
}

type readmeLine struct {
	Path    string
	ID      string
	Title   string
	Aliases string
}

func (s *Store) writeReadme() error {
	root := s.memoryRoot()
	lines := []readmeLine{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			if path == root {
				return err
			}
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if entry.IsDir() {
			if rel == ".git" {
				return fs.SkipDir
			}
			return nil
		}
		if rel == ReadmeFile || !strings.HasSuffix(rel, ".md") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		if strings.HasPrefix(rel, PreferencesDir+"/") {
			file := ParsePreferenceFile(string(raw))
			lines = append(lines, readmeLine{Path: rel, ID: file.ID,
				Aliases: strings.Join(file.Aliases, ", ")})
			return nil
		}
		doc, ok := ParseDocument(string(raw))
		if !ok {
			lines = append(lines, readmeLine{Path: rel})
			return nil
		}
		lines = append(lines, readmeLine{Path: rel, ID: doc.ID, Title: doc.Title,
			Aliases: strings.Join(fileAliases(doc), ", ")})
		return nil
	})
	if err != nil {
		return err
	}
	sort.Slice(lines, func(i, j int) bool { return lines[i].Path < lines[j].Path })
	var b strings.Builder
	if err := readme.Execute(&b, lines); err != nil {
		return err
	}
	where := filepath.Join(root, ReadmeFile)
	if was, err := os.ReadFile(where); err == nil && string(was) == b.String() {
		return nil
	}
	return writeAtomic(where, b.String())
}

func (s *Store) writeRow(d StandingDocument) error {
	_, err := s.q.Exec(
		`UPDATE standing_documents
		 SET title = ?, brief = ?, notes = ?, version = ?, updated_at = ?,
		     aliases = ?, kind = ?, status = ?, type = ?
		 WHERE id = ?`,
		d.Title, d.Brief, d.Notes, d.Version, d.UpdatedAt,
		jsonList(d.Aliases), d.Kind, d.Status, d.Type, d.ID)
	return err
}

func (s *Store) ReadBackEdits() ([]StandingDocument, error) {
	if !s.treeOn() {
		return nil, nil
	}
	s, release := s.Apart().holdTree()
	defer release()
	s.tree.where = nil
	files, err := s.scanTree()
	if err != nil {
		return nil, err
	}
	if _, err := s.treeIndex(); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	edited := []StandingDocument{}
	for _, file := range files {
		if seen[file.doc.ID] || s.tree.where[file.doc.ID] != file.path {
			continue
		}
		seen[file.doc.ID] = true
		row, err := s.GetStandingDocument(file.doc.ID)
		if err != nil || !Filed(row) {
			continue
		}
		fields := contentDiffers(row, file.doc)
		if !file.legacy && row.Type != file.doc.Type {
			fields = append(fields, "type")
		}
		if len(fields) == 0 {
			continue
		}
		d := row
		d.Title, d.Brief, d.Aliases = file.doc.Title, file.doc.Brief, file.doc.Aliases
		d.Type = file.doc.Type
		if SubjectKind(file.doc.Kind) && SubjectKind(row.Kind) && row.ID != OwnerID {
			d.Kind = file.doc.Kind
		}
		if ValidStatus(file.doc.Status) && SubjectKind(row.Kind) && row.ID != OwnerID {
			d.Status = file.doc.Status
		}
		if d.Title == "" {
			d.Title = row.Title
		}
		d, _ = s.named(d, row, false)
		if file.doc.Notes != unixText(row.Notes) {
			d.Notes = file.doc.Notes
			d.Version++
		}
		d.UpdatedAt = now()
		placed, undo, err := s.placeFile(d)
		if err != nil {
			continue
		}
		if err := s.Tx(func(tx *Store) error {
			if err := tx.writeRow(placed); err != nil {
				return err
			}
			_ = tx.indexStanding(placed)
			return tx.Append(EventStandingHandEdited, EventIDs{StandingID: placed.ID},
				map[string]any{
					"id": placed.ID, "title": placed.Title, "path": file.path,
					"version": placed.Version, "fields": fields, "by": "owner", "text": file.raw,
				})
		}); err != nil {
			undo()
			continue
		}
		edited = append(edited, placed)
	}
	preferences := s.readBackPreferenceEdits()
	if len(edited) == 0 && len(preferences) == 0 {
		return edited, nil
	}
	message := fmt.Sprintf("Owner: %d documents edited by hand", len(edited)+len(preferences))
	switch {
	case len(edited) == 1 && len(preferences) == 0:
		message = "Owner: " + edited[0].Title + " edited by hand"
	case len(edited) == 0 && len(preferences) == 1:
		message = "Owner: " + preferences[0] + " edited by hand"
	}
	s.commitNoting(message, append(s.takePending(), preferences...))
	return edited, nil
}

func (s *Store) migrateTree() {
	if !s.treeOn() {
		return
	}
	s, release := s.holdTree()
	defer release()
	written, paths, err := s.fileEveryRow()
	if err != nil {
		_ = s.Append(EventMemoryMigrationFailed, EventIDs{}, map[string]any{
			"written": len(written), "why": err.Error(),
		})
	}
	if len(paths) == 0 {
		return
	}
	if len(written) == 0 && !s.uncommitted(paths) {
		return
	}
	message := RecoveryMessage
	if len(written) > 0 {
		message = MigrationMessage
		_ = s.Append(EventMemoryMigrated, EventIDs{}, map[string]any{
			"files": len(written), "paths": written,
		})
	}
	for _, path := range paths {
		delete(s.tree.pending, path)
	}
	s.commitNoting(message, paths)
}

func (s *Store) fileEveryRow() ([]string, []string, error) {
	s.tree.where = nil
	where, err := s.treeIndex()
	if err != nil {
		return nil, nil, err
	}
	rows, err := s.q.Query("SELECT " + standingColumns + " FROM standing_documents" +
		" ORDER BY created_at ASC, id ASC")
	if err != nil {
		return nil, nil, err
	}
	documents := []StandingDocument{}
	for rows.Next() {
		d, err := scanStanding(rows)
		if err != nil {
			rows.Close()
			return nil, nil, err
		}
		documents = append(documents, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	written, paths := []string{}, []string{}
	root := s.memoryRoot()
	for _, d := range documents {
		if !Filed(d) {
			continue
		}
		if held := where[d.ID]; held != "" {
			paths = append(paths, held)
			continue
		}
		path := s.choosePath(d, "", where)
		if err := writeAtomic(filepath.Join(root, filepath.FromSlash(path)),
			RenderDocument(d)); err != nil {
			return written, paths, err
		}
		where[d.ID] = path
		written, paths = append(written, path), append(paths, path)
	}
	return written, paths, nil
}

func (s *Store) uncommitted(paths []string) bool {
	root := s.memoryRoot()
	if _, err := exec.LookPath("git"); err != nil {
		return false
	}
	if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
		return true
	}
	status, err := git(root, append([]string{"status", "--porcelain", "--"}, paths...)...)
	return err != nil || strings.TrimSpace(status) != ""
}

func (s *Store) MemoryCommit() string {
	if s == nil || !s.treeOn() {
		return ""
	}
	root := s.memoryRoot()
	if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
		return ""
	}
	if _, err := exec.LookPath("git"); err != nil {
		return ""
	}
	out, err := git(root, "rev-parse", "-q", "--verify", "HEAD^{commit}")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func (s *Store) MemoryArchive(head string) ([]byte, error) {
	if strings.TrimSpace(head) == "" {
		return nil, errors.New("there is no memory commit to archive")
	}
	cmd := gitCommand(s.memoryRoot(), "archive", "--format=tar.gz", head)
	var errOut strings.Builder
	cmd.Stderr = &errOut
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git archive: %v: %s", err, strings.TrimSpace(errOut.String()))
	}
	return out, nil
}
