package store

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	sqlited "modernc.org/sqlite"
)

const SQLTimeout = 3 * time.Second

const SQLRowCap = 10_000

var ReadSurface = []string{
	"observations", "messages", "messages_fts",
	"tasks_read", "steps_read", "proposals_read", "events", "artifacts",
	"transcript_lines", "transcript_fts", "timeline", "record_fts",
	"outbox_read", "notes", "shares_read",
	"standing_documents", "boxes_read", "id_aliases", "wakes",
}

var surfaceViews = map[string]string{
	"tasks_read": "tasks", "steps_read": "steps", "proposals_read": "proposals",
	"outbox_read": "outbox", "shares_read": "shares", "boxes_read": "boxes",
}

var surfaceWithheld = map[string][]string{
	"standing_documents": {"sources"},
}

var surfaceVTabs = map[string]bool{
	"messages_fts": true, "transcript_fts": true, "record_fts": true,
	"json_each": true, "json_tree": true,
}

const limitAttached = 7

type SQLAnswer struct {
	Columns []string

	Rows [][]any

	Cut int

	CutAtLeast bool
}

type reader struct {
	mu    sync.Mutex
	once  sync.Once
	err   error
	ro    *sql.DB
	roAt  *sql.Conn
	sfc   *sql.DB
	sfcAt *sql.Conn

	named map[int64]string

	open map[int64]bool

	real map[string]bool
}

func (s *Store) ReadOnlySQL(ctx context.Context, query string) (*SQLAnswer, error) {
	if s.read == nil {
		return nil, fmt.Errorf("this store has no read surface")
	}
	r := s.read
	r.once.Do(func() { r.err = r.start(ctx, s.path, s.db) })
	if r.err != nil {
		return nil, fmt.Errorf("the record's read surface could not be opened: %w", r.err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	statement := trimStatement(query)
	if statement == "" {
		return nil, fmt.Errorf("there is no query to run")
	}

	if st, err := r.sfcAt.PrepareContext(ctx, statement); err != nil {
		return nil, r.offSurface(err)
	} else if err := st.Close(); err != nil {
		return nil, err
	}

	if st, err := r.sfcAt.PrepareContext(ctx,
		"SELECT * FROM (\n"+statement+"\n)"); err != nil {
		return nil, r.notOneQuery(ctx, statement, err)
	} else if err := st.Close(); err != nil {
		return nil, err
	}

	if err := r.plan(ctx, statement); err != nil {
		return nil, err
	}
	return r.rows(ctx, statement)
}

func trimStatement(query string) string {
	out := strings.TrimSpace(query)
	for strings.HasSuffix(out, ";") {
		out = strings.TrimSpace(strings.TrimSuffix(out, ";"))
	}
	return out
}

func (r *reader) start(ctx context.Context, path string, main *sql.DB) error {
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("this store has no file to read")
	}
	ro, err := sql.Open("sqlite", readOnlyDSN(path))
	if err != nil {
		return err
	}
	ro.SetMaxOpenConns(1)
	held, err := ro.Conn(ctx)
	if err != nil {
		ro.Close()
		return err
	}
	if _, err := sqlited.Limit(held, limitAttached, 0); err != nil {
		held.Close()
		ro.Close()
		return err
	}
	r.ro, r.roAt = ro, held
	return r.surface(ctx, main)
}

func readOnlyDSN(path string) string {
	q := url.Values{}
	q.Set("mode", "ro")
	q.Set("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "query_only(1)")
	safe := strings.NewReplacer("?", "%3f", "#", "%23").Replace(path)
	return "file:" + safe + "?" + q.Encode()
}

func (r *reader) surface(ctx context.Context, main *sql.DB) error {
	on := map[string]bool{}
	for _, name := range ReadSurface {
		on[name] = true
	}

	openable := map[string]bool{}
	for name := range on {
		openable[name] = true
	}
	for _, under := range surfaceViews {
		openable[under] = true
	}

	sfc, err := sql.Open("sqlite", "file:"+surfaceName()+"?mode=memory&cache=shared")
	if err != nil {
		return err
	}
	sfc.SetMaxOpenConns(1)
	at, err := sfc.Conn(ctx)
	if err != nil {
		sfc.Close()
		return err
	}
	r.sfc, r.sfcAt = sfc, at
	r.named, r.open, r.real = map[int64]string{1: "sqlite_master"}, map[int64]bool{}, map[string]bool{}

	rows, err := main.Query(
		`SELECT type, name, tbl_name, COALESCE(sql, ''), rootpage FROM sqlite_master ORDER BY rowid`)
	if err != nil {
		return err
	}
	type object struct{ kind, name, table, ddl string }
	objects := []object{}
	for rows.Next() {
		var o object
		var root int64
		if err := rows.Scan(&o.kind, &o.name, &o.table, &o.ddl, &root); err != nil {
			rows.Close()
			return err
		}
		r.real[o.name] = true
		if root > 0 {
			r.named[root] = o.name
			if openable[o.table] {
				r.open[root] = true
			}
		}
		objects = append(objects, o)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	for _, o := range objects {
		switch {
		case o.kind == "view" && on[o.name]:

			ddl, err := viewAsTable(main, o.name)
			if err != nil {
				return err
			}
			if _, err := at.ExecContext(ctx, ddl); err != nil {
				return fmt.Errorf("%s: %w", o.name, err)
			}
		case o.kind == "table" && on[o.name] && surfaceWithheld[o.name] != nil:
			if err := r.withhold(ctx, main, o.name); err != nil {
				return err
			}
		case o.kind == "index" && surfaceWithheld[o.table] != nil:
		case o.kind == "table" && on[o.name],
			o.kind == "index" && on[o.table] && o.ddl != "":
			if _, err := at.ExecContext(ctx, o.ddl); err != nil {
				return fmt.Errorf("%s: %w", o.name, err)
			}
		}
	}
	if _, err := at.ExecContext(ctx, "PRAGMA query_only = 1"); err != nil {
		return err
	}
	_, err = sqlited.Limit(at, limitAttached, 0)
	return err
}

var surfaceNames struct {
	sync.Mutex
	n int
}

func surfaceName() string {
	surfaceNames.Lock()
	defer surfaceNames.Unlock()
	surfaceNames.n++
	return fmt.Sprintf("errata-read-surface-%d", surfaceNames.n)
}

func (r *reader) withhold(ctx context.Context, main *sql.DB, name string) error {
	names, typed, err := columnsOf(main, name, surfaceWithheld[name])
	if err != nil {
		return err
	}
	if _, err := r.sfcAt.ExecContext(ctx, fmt.Sprintf("CREATE TEMP TABLE %q (%s)",
		name, strings.Join(typed, ", "))); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	quoted := make([]string, len(names))
	for i, column := range names {
		quoted[i] = fmt.Sprintf("%q", column)
	}
	for _, statement := range []string{
		"PRAGMA query_only = 0",
		fmt.Sprintf("CREATE TEMP VIEW %q AS SELECT %s FROM main.%q", name,
			strings.Join(quoted, ", "), name),
		"PRAGMA query_only = 1",
	} {
		if _, err := r.roAt.ExecContext(ctx, statement); err != nil {
			_, _ = r.roAt.ExecContext(ctx, "PRAGMA query_only = 1")
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

func viewAsTable(main *sql.DB, name string) (string, error) {
	_, columns, err := columnsOf(main, name, nil)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("CREATE TABLE %q (%s)", name, strings.Join(columns, ", ")), nil
}

func columnsOf(main *sql.DB, name string, withheld []string) ([]string, []string, error) {
	rows, err := main.Query(fmt.Sprintf("PRAGMA table_info(%q)", name))
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	names, columns := []string{}, []string{}
	for rows.Next() {
		var cid int
		var column, kind string
		var notNull, primary int
		var dflt any
		if err := rows.Scan(&cid, &column, &kind, &notNull, &dflt, &primary); err != nil {
			return nil, nil, err
		}
		if slices.Contains(withheld, column) {
			continue
		}
		if strings.TrimSpace(kind) == "" {
			kind = "TEXT"
		}
		names = append(names, column)
		columns = append(columns, fmt.Sprintf("%q %s", column, kind))
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	if len(columns) == 0 {
		return nil, nil, fmt.Errorf("%s has no columns", name)
	}
	return names, columns, nil
}

func (r *reader) Close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, conn := range []*sql.Conn{r.roAt, r.sfcAt} {
		if conn != nil {
			conn.Close()
		}
	}
	for _, db := range []*sql.DB{r.ro, r.sfc} {
		if db != nil {
			db.Close()
		}
	}
	r.roAt, r.sfcAt, r.ro, r.sfc = nil, nil, nil, nil
}

func (r *reader) offSurface(err error) error {
	text := err.Error()
	name, named := nameIn(text, "no such table: ")
	if !named {
		name, named = nameIn(text, "no such view: ")
	}
	if !named {
		return fmt.Errorf("%s", text)
	}
	if r.real[name] {
		return fmt.Errorf("%s is off the record's read surface. The tables this tool "+
			"reads are the ones named in its description, and there is no way round "+
			"the list", name)
	}
	return fmt.Errorf("there is no %s on the record. The tables this tool reads are "+
		"the ones named in its description", name)
}

func (r *reader) notOneQuery(ctx context.Context, statement string, parse error) error {
	ran, cancel := context.WithTimeout(ctx, SQLTimeout)
	defer cancel()
	if _, err := r.sfcAt.ExecContext(ran, statement); err != nil {
		return fmt.Errorf("%s", err.Error())
	}
	return fmt.Errorf("this tool runs one SELECT and nothing else, and SQLite did not "+
		"read this as one: %s", parse.Error())
}

func (r *reader) plan(ctx context.Context, statement string) error {
	rows, err := r.roAt.QueryContext(ctx, "EXPLAIN "+statement)
	if err != nil {
		return fmt.Errorf("%s", err.Error())
	}
	opened := []int64{}
	elsewhere := false
	for rows.Next() {
		var addr int64
		var opcode string
		var p1, p2, p3 int64
		var p4 any
		var p5 int64
		var comment any
		if err := rows.Scan(&addr, &opcode, &p1, &p2, &p3, &p4, &p5, &comment); err != nil {
			rows.Close()
			return err
		}
		switch opcode {
		case "OpenRead", "OpenWrite", "ReopenIdx":
			if p3 != 0 {
				elsewhere = true
				continue
			}
			opened = append(opened, p2)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if elsewhere {
		return fmt.Errorf("this tool reads the record itself and no other database")
	}
	for _, root := range opened {
		if r.open[root] {
			continue
		}
		if name, known := r.named[root]; known {
			return fmt.Errorf("%s is off the record's read surface. The tables this "+
				"tool reads are the ones named in its description", name)
		}
		return fmt.Errorf("this statement reads something the record's read surface " +
			"does not carry")
	}
	return r.planVTabs(ctx, statement)
}

func (r *reader) planVTabs(ctx context.Context, statement string) error {
	rows, err := r.roAt.QueryContext(ctx, "EXPLAIN QUERY PLAN "+statement)
	if err != nil {
		return fmt.Errorf("%s", err.Error())
	}
	scanned := []string{}
	for rows.Next() {
		var id, parent, notused int64
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			rows.Close()
			return err
		}
		if name, is := virtualScan(detail); is {
			scanned = append(scanned, name)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, name := range scanned {
		if !surfaceVTabs[name] {
			return fmt.Errorf("%s is off the record's read surface. The tables this "+
				"tool reads are the ones named in its description", name)
		}
	}
	return nil
}

func virtualScan(detail string) (string, bool) {
	const mark = " VIRTUAL TABLE INDEX "
	at := strings.Index(detail, mark)
	if at < 0 || !strings.HasPrefix(detail, "SCAN ") {
		return "", false
	}
	name := strings.TrimSpace(detail[len("SCAN "):at])
	if as := strings.Index(name, " AS "); as >= 0 {
		name = strings.TrimSpace(name[:as])
	}
	return name, name != ""
}

func nameIn(text, prefix string) (string, bool) {
	at := strings.Index(text, prefix)
	if at < 0 {
		return "", false
	}
	name := text[at+len(prefix):]
	if end := strings.Index(name, " ("); end >= 0 {
		name = name[:end]
	}
	name = strings.TrimSpace(name)

	if dot := strings.LastIndex(name, "."); dot >= 0 {
		name = name[dot+1:]
	}
	return name, name != ""
}

func (r *reader) rows(ctx context.Context, statement string) (*SQLAnswer, error) {
	ran, cancel := context.WithTimeout(ctx, SQLTimeout)
	defer cancel()

	rows, err := r.roAt.QueryContext(ran, statement)
	if err != nil {
		return nil, sqlFailure(ran, err)
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	answer := &SQLAnswer{Columns: columns, Rows: [][]any{}}
	for rows.Next() {
		if len(answer.Rows) >= SQLRowCap {

			answer.Cut++
			continue
		}
		values := make([]any, len(columns))
		into := make([]any, len(columns))
		for i := range values {
			into[i] = &values[i]
		}
		if err := rows.Scan(into...); err != nil {
			return nil, sqlFailure(ran, err)
		}
		answer.Rows = append(answer.Rows, values)
	}
	if err := rows.Err(); err != nil {

		if answer.Cut > 0 && ran.Err() != nil {
			answer.CutAtLeast = true
			return answer, nil
		}
		return nil, sqlFailure(ran, err)
	}
	return answer, nil
}

func sqlFailure(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return fmt.Errorf("the query ran longer than %s and was stopped", SQLTimeout)
	}
	return fmt.Errorf("%s", err.Error())
}
