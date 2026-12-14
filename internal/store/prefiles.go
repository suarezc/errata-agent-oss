package store

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

const MemoryDir = "memory"

const PreferencesDir = "knowledge/preferences"

const AgentPreferences = "errata"

const OwnerLink = "user"

const PreferenceType = "preference"

type PreferenceFile struct {
	ID string `json:"id"`

	Path string `json:"path"`

	Aliases []string `json:"aliases"`

	Text string `json:"text"`

	Links []string `json:"links"`

	UpdatedAt string `json:"updatedAt"`
}

var preferenceID = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

const PreferenceIDChars = 80

const EventPreferenceUnreadable = "preferences.unreadable"

func ValidPreferenceID(id string) bool {
	return len(id) <= PreferenceIDChars && preferenceID.MatchString(id) && !ReservedID(id)
}

func ReservedID(id string) bool {
	if id == OwnerLink || id == OwnerID {
		return true
	}
	for prefix := range word {
		if digits, found := strings.CutPrefix(id, prefix); found && digits != "" &&
			strings.Trim(digits, "0123456789") == "" {
			return true
		}
	}
	return false
}

func PreferencePath(id string) string {
	if name, agent := strings.CutPrefix(id, AgentPreferences+"-"); agent && name != "" {
		return AgentPreferences + "/" + name + ".md"
	}
	return id + ".md"
}

var wikilink = regexp.MustCompile(`\[\[([^\]\|#\n]+)(?:[\|#][^\]\n]*)?\]\]`)

func Wikilinks(text string) []string {
	seen, out := map[string]bool{}, []string{}
	for _, found := range wikilink.FindAllStringSubmatch(text, -1) {
		link := strings.TrimSpace(found[1])
		if link == "" || seen[link] {
			continue
		}
		seen[link] = true
		out = append(out, link)
	}
	return out
}

func (s *Store) memoryRoot() string { return filepath.Join(s.dir, MemoryDir) }

func (s *Store) preferenceRoot() string {
	return filepath.Join(s.memoryRoot(), filepath.FromSlash(PreferencesDir))
}

func (s *Store) PreferenceRoot() string { return s.preferenceRoot() }

type reported struct {
	mu   sync.Mutex
	seen map[string]bool
}

func (s *Store) PreferenceFiles() ([]PreferenceFile, error) {
	files, unreadable, err := s.ReadPreferenceFiles()
	if err != nil {
		return nil, err
	}
	for path, why := range unreadable {
		s.reportUnreadable(path, why)
	}
	return files, nil
}

func (s *Store) reportUnreadable(path, why string) {
	if s.unread == nil {
		return
	}
	s.unread.mu.Lock()
	key := path + "\x00" + why
	first := !s.unread.seen[key]
	if s.unread.seen == nil {
		s.unread.seen = map[string]bool{}
	}
	s.unread.seen[key] = true
	s.unread.mu.Unlock()
	if first {
		_ = s.Append(EventPreferenceUnreadable, EventIDs{}, map[string]any{
			"path": PreferencesDir + "/" + path, "why": why,
		})
	}
}

func (s *Store) ReadPreferenceFiles() ([]PreferenceFile, map[string]string, error) {
	root := s.preferenceRoot()
	out, unreadable := []PreferenceFile{}, map[string]string{}
	relative := func(path string) string {
		if rel, err := filepath.Rel(root, path); err == nil {
			return filepath.ToSlash(rel)
		}
		return path
	}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			if path == root && errors.Is(err, fs.ErrNotExist) {
				return fs.SkipAll
			}
			if path == root {
				return err
			}
			unreadable[relative(path)] = err.Error()
			if entry != nil && entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".md") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			unreadable[relative(path)] = err.Error()
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			unreadable[relative(path)] = err.Error()
			return nil
		}
		file := ParsePreferenceFile(string(raw))
		file.Path = relative(path)
		file.UpdatedAt = Stamp(info.ModTime())
		if file.ID == "" {
			file.ID = strings.TrimSuffix(strings.ReplaceAll(file.Path, "/", "-"), ".md")
		}
		out = append(out, file)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, unreadable, nil
}

func (s *Store) PreferenceFile(id string) (PreferenceFile, string, error) {
	id = strings.TrimSpace(id)
	if !ValidPreferenceID(id) {
		return PreferenceFile{}, "", notFound("no preference file is %q", id)
	}
	files, err := s.PreferenceFiles()
	if err != nil {
		return PreferenceFile{}, "", err
	}
	for _, file := range files {
		if file.ID != id {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(s.preferenceRoot(), filepath.FromSlash(file.Path)))
		if err != nil {
			return PreferenceFile{}, "", err
		}
		return file, string(raw), nil
	}
	return PreferenceFile{}, "", notFound("no preference file is %q", id)
}

func (s *Store) WritePreferenceFile(file PreferenceFile) (PreferenceFile, string, error) {
	written, raws, err := s.WritePreferenceFiles([]PreferenceFile{file})
	if len(written) == 0 {
		return PreferenceFile{}, "", err
	}
	return written[0], raws[0], err
}

func (s *Store) WritePreferenceFiles(files []PreferenceFile) ([]PreferenceFile, []string, error) {
	if err := s.OwnsMemory(); err != nil {
		return nil, nil, err
	}
	type staged struct {
		file    PreferenceFile
		raw     string
		where   string
		scratch string
	}
	plan := make([]staged, 0, len(files))
	for _, file := range files {
		file.ID = strings.TrimSpace(file.ID)
		if !ValidPreferenceID(file.ID) {
			return nil, nil, fmt.Errorf("%q is not a preference file id", file.ID)
		}
		file.Path = PreferencePath(file.ID)
		where := filepath.Join(s.preferenceRoot(), filepath.FromSlash(file.Path))
		plan = append(plan, staged{file: file, raw: RenderPreferenceFile(file), where: where,
			scratch: where + ".writing"})
	}
	clear := func(upTo int) {
		for _, one := range plan[:upTo] {
			_ = os.Remove(one.scratch)
		}
	}
	for i, one := range plan {
		if err := os.MkdirAll(filepath.Dir(one.where), 0o700); err != nil {
			clear(i)
			return nil, nil, err
		}
		if err := os.WriteFile(one.scratch, []byte(one.raw), 0o600); err != nil {
			clear(i)
			return nil, nil, err
		}
	}
	prior := make([]undoFile, 0, len(plan))
	for _, one := range plan {
		raw, err := os.ReadFile(one.where)
		prior = append(prior, undoFile{path: one.where, raw: raw, held: err == nil})
	}
	s.onRollback(func() {
		for _, file := range prior {
			if file.held {
				_ = writeAtomic(file.path, string(file.raw))
				continue
			}
			_ = os.Remove(file.path)
		}
	})
	for i, one := range plan {
		if err := os.Rename(one.scratch, one.where); err != nil {
			for _, rest := range plan[i:] {
				_ = os.Remove(rest.scratch)
			}
			return nil, nil, err
		}
	}
	written, raws := make([]PreferenceFile, 0, len(plan)), make([]string, 0, len(plan))
	var indexErr error
	for _, one := range plan {
		file := ParsePreferenceFile(one.raw)
		file.Path, file.UpdatedAt = one.file.Path, now()
		s.notePending(PreferencesDir + "/" + file.Path)
		if err := s.indexPreference(file); err != nil && indexErr == nil {
			indexErr = err
		}
		written, raws = append(written, file), append(raws, one.raw)
	}
	if indexErr != nil {
		return written, raws, fmt.Errorf("%w: %v", ErrNotIndexed, indexErr)
	}
	return written, raws, nil
}

var ErrNotIndexed = errors.New("the preference files are written but not indexed")

func (s *Store) preferenceAt(path string) (string, error) {
	clean := filepath.ToSlash(filepath.Clean(filepath.FromSlash(path)))
	if clean != path || !strings.HasSuffix(clean, ".md") || strings.HasPrefix(clean, "../") ||
		clean == ".." || filepath.IsAbs(clean) {
		return "", fmt.Errorf("%q is not a path under %s", path, PreferencesDir)
	}
	return filepath.Join(s.preferenceRoot(), filepath.FromSlash(clean)), nil
}

func (s *Store) RemovePreferenceFile(file PreferenceFile) (string, error) {
	if err := s.OwnsMemory(); err != nil {
		return "", err
	}
	where, err := s.preferenceAt(file.Path)
	if err != nil {
		return "", err
	}
	raw, err := os.ReadFile(where)
	if err != nil {
		return "", err
	}
	if err := os.Remove(where); err != nil {
		return "", err
	}
	s.onRollback(func() { _ = writeAtomic(where, string(raw)) })
	s.notePending(PreferencesDir + "/" + file.Path)
	return string(raw), s.reindex(file.ID, nil)
}

var ErrNotOwnMemory = errors.New("the record does not have its directory to itself")

func (s *Store) OwnsMemory() error {
	name := filepath.Base(s.path)
	if name == DBFile {
		return nil
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return err
	}
	others := []string{}
	for _, entry := range entries {
		switch entry.Name() {
		case name, name + "-wal", name + "-shm", name + "-journal", MemoryDir, VaultKeyFile:
			continue
		}
		others = append(others, entry.Name())
	}
	if len(others) == 0 {
		return nil
	}
	shown := others
	if len(shown) > 3 {
		shown = shown[:3]
	}
	return fmt.Errorf("%w: the preference files are written beside the record, into %s, "+
		"and %s also holds %s. Put a copy alone in an empty directory of its own",
		ErrNotOwnMemory, s.memoryRoot(), s.dir, strings.Join(shown, ", "))
}

func (s *Store) indexPreference(file PreferenceFile) error {
	return s.reindex(file.ID, preferencePassages(file))
}

func preferencePassages(file PreferenceFile) []indexed {
	return []indexed{{
		Hit: file.ID, ID: file.ID, Kind: RecordStanding, Title: file.ID,
		Heading:  strings.Join(file.Aliases, ", "),
		At:       file.UpdatedAt,
		Passages: paragraphsOf(file.Text),
	}}
}

func RenderPreferenceFile(file PreferenceFile) string {
	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString("id: " + file.ID + "\n")
	b.WriteString("type: " + PreferenceType + "\n")
	b.WriteString("aliases: [" + strings.Join(yamlWords(file.Aliases), ", ") + "]\n")
	b.WriteString("---\n\n")
	if text := strings.TrimSpace(file.Text); text != "" {
		b.WriteString(text + "\n")
	}
	return b.String()
}

var plainWord = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._/-]*$`)

func yamlWords(words []string) []string {
	out := []string{}
	for _, word := range words {
		word = strings.TrimSpace(word)
		if word == "" {
			continue
		}
		if plainWord.MatchString(word) {
			out = append(out, word)
			continue
		}
		out = append(out, strconv.Quote(word))
	}
	return out
}

func ParsePreferenceFile(raw string) PreferenceFile {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	file := PreferenceFile{Aliases: []string{}}
	body := raw
	if rest, found := strings.CutPrefix(raw, "---\n"); found {
		if head, tail, closed := strings.Cut(rest, "\n---\n"); closed {
			readFrontmatter(&file, head)
			body = tail
		}
	}
	file.Text = strings.TrimSpace(body)
	file.Links = Wikilinks(file.Text)
	return file
}

func readFrontmatter(file *PreferenceFile, head string) {
	for _, line := range strings.Split(head, "\n") {
		key, value, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		value = strings.TrimSpace(value)
		switch strings.TrimSpace(key) {
		case "id":
			file.ID = value
		case "aliases":
			file.Aliases = flowList(value)
		}
	}
}

func flowList(value string) []string {
	value = strings.TrimSpace(value)
	value = strings.TrimSuffix(strings.TrimPrefix(value, "["), "]")
	out, current, quoted := []string{}, strings.Builder{}, false
	flush := func() {
		word := strings.TrimSpace(current.String())
		current.Reset()
		if unquoted, err := strconv.Unquote(word); err == nil {
			word = unquoted
		}
		if word != "" {
			out = append(out, word)
		}
	}
	for i := 0; i < len(value); i++ {
		ch := value[i]
		switch {
		case ch == '\\' && quoted && i+1 < len(value):
			current.WriteByte(ch)
			i++
			current.WriteByte(value[i])
		case ch == '"':
			quoted = !quoted
			current.WriteByte(ch)
		case ch == ',' && !quoted:
			flush()
		default:
			current.WriteByte(ch)
		}
	}
	flush()
	return out
}

func gitCommand(dir string, args ...string) *exec.Cmd {
	cmd := exec.Command("git", append([]string{"--literal-pathspecs", "-C", dir,
		"-c", "user.name=errata-agent", "-c", "user.email=agent@errata.example",
		"-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...)
	env := []string{}
	for _, pair := range os.Environ() {
		if !strings.HasPrefix(pair, "GIT_") {
			env = append(env, pair)
		}
	}
	cmd.Env = env
	return cmd
}

func git(dir string, args ...string) (string, error) {
	out, err := gitCommand(dir, args...).CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("git %s: %v: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}
