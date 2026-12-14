package turnlog

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	KindModel = "model"

	KindTool = "tool"

	KindAction = "action"

	KindAmend = "amend"

	KindCompact = "compact"

	KindItem = "item"
)

const (
	SeatAgent = "agent"

	SeatWorker = "worker"

	SeatWriter = "writer"

	SeatVerdict = "verdict"
)

var Now = time.Now

const Stamp = "2006-01-02T15:04:05.000Z"

var Commit = "dev"

func Hash(text string) string {
	if text == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:8])
}

type Turn struct {
	N    int    `json:"n"`
	At   string `json:"at"`
	Kind string `json:"kind"`
	Seat string `json:"role"`

	Commit     string `json:"commit,omitempty"`
	PromptHash string `json:"prompt_hash,omitempty"`

	ToolsHash string         `json:"tools_hash,omitempty"`
	Params    map[string]any `json:"params,omitempty"`
	Provider  string         `json:"provider,omitempty"`
	Model     string         `json:"model,omitempty"`
	System    string         `json:"system,omitempty"`
	Prompt    string         `json:"prompt,omitempty"`

	Input    any    `json:"input,omitempty"`
	RawReply string `json:"raw_reply,omitempty"`

	Said bool `json:"said,omitempty"`

	Reasoning  []string `json:"reasoning,omitempty"`
	ToolName   string   `json:"tool_name,omitempty"`
	ToolInput  string   `json:"tool_input,omitempty"`
	ToolOutput string   `json:"tool_output,omitempty"`

	ToolOutputRaw string `json:"tool_output_raw,omitempty"`

	Screenshot string `json:"screenshot,omitempty"`
	Usage      any    `json:"usage,omitempty"`
	DurationMs int64  `json:"duration_ms,omitempty"`

	// A model turn sets SentAt, FirstOutputAt and DoneAt. A timed tool turn sets StartedAt and DoneAt. Each is a UTC Stamp.
	SentAt        string `json:"sent_at,omitempty"`
	FirstOutputAt string `json:"first_output_at,omitempty"`
	StartedAt     string `json:"started_at,omitempty"`
	DoneAt        string `json:"done_at,omitempty"`

	Unexpressed string `json:"unexpressed,omitempty"`
}

func StepPath(taskID, stepID string) string {
	return filepath.Join("tasks", taskID, "steps", stepID+".jsonl")
}

func TaskPath(taskID string) string {
	return filepath.Join("tasks", taskID, "orchestrator.jsonl")
}

func ChannelPath(channel string) string {
	if channel == "" {
		channel = "channel"
	}
	return filepath.Join("channel", channel+".jsonl")
}

// WatchPath is the turn log of one watch's verdict steps.
func WatchPath(wakeID string) string {
	return filepath.Join("watches", wakeID+".jsonl")
}

func ShotPath(taskID, stepID string, n int) string {
	return filepath.Join("tasks", taskID, "steps", stepID, fmt.Sprintf("shot-%d.png", n))
}

func FilePath(taskID, stepID, name string) string {
	return filepath.Join("tasks", taskID, "steps", stepID, name)
}

func MediaPath(channel, name string) string {
	if channel == "" {
		channel = "channel"
	}
	return filepath.Join("channel", channel, "media", name)
}

func LastShot(dataDir, taskID, stepID string) (string, int) {
	entries, err := os.ReadDir(filepath.Dir(filepath.Join(dataDir, ShotPath(taskID, stepID, 1))))
	if err != nil {
		return "", 0
	}
	highest := 0
	for _, entry := range entries {
		if n := shotNumber(entry.Name()); !entry.IsDir() && n > highest {
			highest = n
		}
	}
	if highest == 0 {
		return "", 0
	}
	return ShotPath(taskID, stepID, highest), highest
}

func shotNumber(name string) int {
	if !strings.HasPrefix(name, "shot-") || !strings.HasSuffix(name, ".png") {
		return 0
	}
	digits := strings.TrimSuffix(strings.TrimPrefix(name, "shot-"), ".png")
	if digits == "" {
		return 0
	}
	n := 0
	for _, r := range digits {
		if r < '0' || r > '9' {
			return 0
		}
		n = n*10 + int(r-'0')
	}
	return n
}

func WriteShot(dataDir, relPath string, png []byte) error {
	return WriteFile(dataDir, relPath, png)
}

// WriteFile keeps a new file of the record. It refuses a path already kept.
func WriteFile(dataDir, relPath string, body []byte) error {
	path := filepath.Join(dataDir, relPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := file.Write(body); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

var appendLock sync.Mutex

func Append(dataDir, relPath string, turn Turn) error {
	_, err := Appended(dataDir, relPath, turn)
	return err
}

func Appended(dataDir, relPath string, turn Turn) (Turn, error) {
	appendLock.Lock()
	defer appendLock.Unlock()

	if turn.Commit == "" {
		turn.Commit = Commit
	}
	if turn.At == "" {
		turn.At = Now().UTC().Format(Stamp)
	}
	path := filepath.Join(dataDir, relPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return Turn{}, err
	}
	existing, err := lastN(path)
	if err != nil {
		return Turn{}, err
	}
	turn.N = existing + 1
	line, err := json.Marshal(turn)
	if err != nil {
		return Turn{}, err
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return Turn{}, err
	}
	if _, err := file.Write(append(line, '\n')); err != nil {
		file.Close()
		return Turn{}, err
	}

	if err := file.Sync(); err != nil {
		file.Close()
		return Turn{}, err
	}
	return turn, file.Close()
}

func IDsOf(relPath string) (taskID, stepID string) {
	parts := strings.Split(filepath.ToSlash(relPath), "/")
	if len(parts) < 2 || parts[0] != "tasks" {
		return "", ""
	}
	taskID = parts[1]
	if len(parts) == 4 && parts[2] == "steps" {
		stepID = strings.TrimSuffix(parts[3], ".jsonl")
	}
	return taskID, stepID
}

// ReadFrom returns the bytes of a turn log from byte offset from, which is
// the start of a line, and the log's size. A log that does not exist is empty.
func ReadFrom(dataDir, relPath string, from int64) ([]byte, int64, error) {
	file, err := os.Open(filepath.Join(dataDir, relPath))
	if os.IsNotExist(err) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, 0, err
	}
	if from >= info.Size() {
		return nil, info.Size(), nil
	}
	if _, err := file.Seek(from, io.SeekStart); err != nil {
		return nil, 0, err
	}
	raw, err := io.ReadAll(file)
	return raw, info.Size(), err
}

// ReadFile returns a file of the record that WriteFile or WriteTools kept.
func ReadFile(dataDir, relPath string) ([]byte, error) {
	return os.ReadFile(filepath.Join(dataDir, relPath))
}

func Read(dataDir, relPath string) ([]Turn, error) {
	raw, _, err := ReadFrom(dataDir, relPath, 0)
	if err != nil {
		return nil, err
	}
	if raw == nil {
		return []Turn{}, nil
	}

	complete := len(raw) > 0 && raw[len(raw)-1] == '\n'
	lines := strings.Split(string(raw), "\n")
	out := []Turn{}
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		last := i == len(lines)-1 || (i == len(lines)-2 && !complete && strings.TrimSpace(lines[len(lines)-1]) == "")
		var turn Turn
		if err := json.Unmarshal([]byte(line), &turn); err != nil {
			if last || (!complete && i == len(lines)-1) {
				break
			}
			return nil, fmt.Errorf("%s: %w", relPath, err)
		}
		out = append(out, turn)
	}
	return out, nil
}

func CopyTo(w io.Writer, dataDir, relPath string) error {
	file, err := os.Open(filepath.Join(dataDir, relPath))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = io.Copy(w, file)
	return err
}

func count(path string) (int, error) {
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer file.Close()
	n := 0
	buf := make([]byte, 32<<10)
	for {
		read, err := file.Read(buf)
		for _, b := range buf[:read] {
			if b == '\n' {
				n++
			}
		}
		if err == io.EOF {
			return n, nil
		}
		if err != nil {
			return 0, err
		}
	}
}

// lastN returns the n of the last complete line, reading back from the end of
// the file; a partial last line is not counted, as in count. It falls back to
// count when that line has no n.
func lastN(path string) (int, error) {
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return 0, err
	}
	end := info.Size()
	var tail []byte
	lineEnd := -1
	for pos := end; pos > 0; {
		size := int64(64 << 10)
		if size > pos {
			size = pos
		}
		pos -= size
		chunk := make([]byte, size)
		if _, err := file.ReadAt(chunk, pos); err != nil {
			return 0, err
		}
		tail = append(chunk, tail...)
		if lineEnd < 0 {
			lineEnd = bytes.LastIndexByte(tail, '\n')
			if lineEnd < 0 {
				continue
			}
		} else {
			lineEnd += len(chunk)
		}
		start := bytes.LastIndexByte(tail[:lineEnd], '\n')
		if start < 0 && pos > 0 {
			continue
		}
		var line struct {
			N int `json:"n"`
		}
		if json.Unmarshal(tail[start+1:lineEnd], &line) != nil || line.N < 1 {
			return count(path)
		}
		return line.N, nil
	}
	if lineEnd < 0 {
		return 0, nil
	}
	return count(path)
}

func ToolsPath(taskID, stepID string, n int) string {
	name := "tools.json"
	if n > 1 {
		name = fmt.Sprintf("tools-%d.json", n)
	}
	return filepath.Join("tasks", taskID, "steps", stepID, name)
}

func ToolSets(dataDir, taskID, stepID string) []ToolSet {
	out := []ToolSet{}
	for n := 1; ; n++ {
		rel := ToolsPath(taskID, stepID, n)
		raw, err := ReadFile(dataDir, rel)
		if err != nil {
			return out
		}
		out = append(out, ToolSet{Path: rel, Hash: Hash(string(raw)), Raw: raw})
	}
}

type ToolSet struct {
	Path string          `json:"path"`
	Hash string          `json:"hash"`
	Raw  json.RawMessage `json:"tools"`
}

func WriteTools(dataDir, taskID, stepID string, defs any) (string, error) {
	raw, err := json.MarshalIndent(defs, "", "  ")
	if err != nil {
		return "", err
	}

	raw = append(raw, '\n')
	hash := Hash(string(raw))
	for _, set := range ToolSets(dataDir, taskID, stepID) {
		if set.Hash == hash {
			return hash, nil
		}
	}
	n := len(ToolSets(dataDir, taskID, stepID)) + 1
	path := filepath.Join(dataDir, ToolsPath(taskID, stepID, n))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}

	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	if _, err := file.Write(raw); err != nil {
		file.Close()
		return "", err
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	return hash, nil
}
