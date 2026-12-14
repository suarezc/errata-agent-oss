package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const DBFile = "errata-agent.db"

var ErrNotFound = errors.New("not found")

func notFound(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrNotFound, fmt.Sprintf(format, args...))
}

type dbtx interface {
	Exec(query string, args ...any) (sql.Result, error)
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

type Store struct {
	db *sql.DB
	q  dbtx

	dir string

	path string

	sealer *sealer

	read *reader

	unread *reported

	vec *vectorSlot

	tree *memoryTree

	apart *claim

	hooks *[]func()

	undo *[]func()

	treeHeld bool
}

func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return OpenFile(filepath.Join(dir, DBFile))
}

func OpenFile(path string) (*Store, error) {
	dir := filepath.Dir(path)
	if err := ownerOnly(path); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		return nil, err
	}

	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	key, err := vaultSealer(dir, true)
	if err != nil {
		db.Close()
		return nil, err
	}
	s := &Store{db: db, dir: dir, path: path, sealer: key, read: &reader{}, unread: &reported{},
		vec: &vectorSlot{}, tree: newMemoryTree()}
	s.q = db
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	if err := s.sealVault(); err != nil {
		db.Close()
		return nil, err
	}
	s.retireInsights()
	s.settleTaxonomy()
	s.migrateTree()
	s.flattenPreferences()
	s.dropSources()
	s.settleOwnerSeed()
	s.settleLinkNames()
	return s, nil
}

// ownerOnly makes the database file readable by its owner alone. SQLite gives
// the -wal and -shm files it creates the mode of the main file.
func ownerOnly(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	f.Close()
	for _, name := range []string{path, path + "-wal", path + "-shm"} {
		if err := os.Chmod(name, 0o600); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func dsn(path string) string {
	q := url.Values{}
	q.Set("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "foreign_keys(1)")

	safe := strings.NewReplacer("?", "%3f", "#", "%23").Replace(path)
	return "file:" + safe + "?" + q.Encode()
}

func (s *Store) DataDir() string { return s.dir }

func (s *Store) Close() error {
	if s.inTx() {
		return nil
	}
	s.closeVectors()
	s.read.Close()
	return s.db.Close()
}

func (s *Store) inTx() bool {
	_, ok := s.q.(*sql.Tx)
	return ok
}

// inserted runs an INSERT and returns the rowid it gave the row.
func (s *Store) inserted(query string, args ...any) (int64, error) {
	res, err := s.q.Exec(query, args...)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// insertedIf is inserted for an INSERT that ends ON CONFLICT DO NOTHING. It
// reports whether a row was written.
func (s *Store) insertedIf(query string, args ...any) (int64, bool, error) {
	res, err := s.q.Exec(query, args...)
	if err != nil {
		return 0, false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return 0, false, err
	}
	id, err := res.LastInsertId()
	return id, err == nil, err
}

// flag is a boolean as the record's integer columns hold it.
func flag(on bool) int {
	if on {
		return 1
	}
	return 0
}

func (s *Store) with(q dbtx) *Store {
	clone := *s
	clone.q = q
	return &clone
}

func (s *Store) Tx(fn func(*Store) error) error {
	if s.inTx() {
		return fn(s)
	}
	held, release := s.holdTree()
	defer release()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	hooks, undo := []func(){}, []func(){}
	inner := held.with(tx)
	inner.hooks, inner.undo = &hooks, &undo
	unwind := func() {
		for i := len(undo) - 1; i >= 0; i-- {
			undo[i]()
		}
	}
	if err := fn(inner); err != nil {
		tx.Rollback()
		unwind()
		return err
	}
	if err := tx.Commit(); err != nil {
		unwind()
		return err
	}
	for _, hook := range hooks {
		hook()
	}
	return nil
}

func (s *Store) onRollback(fn func()) {
	if s.undo != nil {
		*s.undo = append(*s.undo, fn)
	}
}

func (s *Store) afterCommit(hook func()) {
	if s.hooks != nil {
		*s.hooks = append(*s.hooks, hook)
		return
	}
	hook()
}

const (
	seqStanding    = "d"
	seqEnvironment = "e"

	seqTask       = "t"
	seqStep       = "s"
	seqArtifact   = "a"
	seqProposal   = "p"
	seqCredential = "c"
	seqMemory     = "m"

	seqVaultItem = "v"

	seqNote = "n"

	seqShare = "sh"

	seqLedger = "b"

	seqWake = "w"
)

var word = map[string]string{
	seqStanding:    "doc",
	seqEnvironment: "environment",
	seqTask:        "task",
	seqStep:        "step",
	seqArtifact:    "artifact",
	seqProposal:    "proposal",
	seqCredential:  "credential",
	seqMemory:      "memory",
	seqVaultItem:   "vault",
	seqNote:        "note",
	seqShare:       "share",
	seqLedger:      "entry",
	seqWake:        "wake",
}

func (s *Store) nextID(prefix string) (string, error) {
	kind, ok := word[prefix]
	if !ok {
		return "", fmt.Errorf("store: no kind word for id prefix %q", prefix)
	}
	id, err := newULID(Now())
	if err != nil {
		return "", err
	}
	return kind + "-" + id, nil
}

func IDPattern(kind string) string {
	for prefix, name := range word {
		if name == kind {
			return `(?:` + prefix + `[0-9]+|` + kind + `-[` + crockford + `]{26})`
		}
	}
	panic("store: no id kind " + kind)
}

func Stamp(at time.Time) string {
	return at.UTC().Format("2006-01-02T15:04:05.000") + "Z"
}

var Now = time.Now

func now() string { return Stamp(Now()) }

func ptr[T any](v T) *T { return &v }

func jsonText(v any) string {
	if v == nil {
		return "{}"
	}
	b, err := json.Marshal(v)
	if err != nil {
		panic("store: " + err.Error())
	}
	return string(b)
}

func jsonList(v []string) string {
	if v == nil {
		return "[]"
	}
	return jsonText(v)
}

func parseList(text string) []string {
	out := []string{}
	if strings.TrimSpace(text) == "" {
		return out
	}
	_ = json.Unmarshal([]byte(text), &out)
	if out == nil {
		out = []string{}
	}
	return out
}

func parseMap(text string) map[string]any {
	out := map[string]any{}
	if strings.TrimSpace(text) == "" {
		return out
	}
	_ = json.Unmarshal([]byte(text), &out)
	if out == nil {
		out = map[string]any{}
	}
	return out
}
