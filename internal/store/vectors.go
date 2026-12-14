package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"errata-agent/internal/embed"
)

var ErrNoVectors = errors.New("this server has no semantic index")

type LocateScope string

const (
	LocateRecord LocateScope = "record"

	LocateSubjects LocateScope = "subjects"
)

const VectorBatch = 16

type LocateQuery struct {
	About string
	Scope LocateScope
	Limit int
}

type Located struct {
	ID     string
	Hit    string
	N      int
	Kind   string
	TaskID string
	At     string
	Score  float32
}

type LocateAnswer struct {
	Rows    []Located
	Pending int
}

type VectorStatus struct {
	Model    string
	Passages int
	Embedded int
	Pending  int
	Skipped  int
	Err      string
	// Settled is true once every write so far is indexed or skipped.
	Settled bool
}

const EventVectorSkipped = "vectors.skipped"

const (
	vectorRetry = 5 * time.Second

	vectorRetryMost = 2 * time.Minute
)

type vectorSlot struct{ p atomic.Pointer[vectors] }

type passage struct {
	hit, id, kind, task, at string
	n                       int
	hash                    string
}

type vectors struct {
	embedder embed.Embedder
	retry    time.Duration
	log      io.Writer
	read     *sql.DB

	mu      sync.RWMutex
	model   string
	flat    []float32
	slot    map[string]int
	roots   map[string][]passage
	pending map[string]string
	skipped map[string]bool
	lastErr string

	dirtyMu sync.Mutex
	dirty   map[string][]indexed
	all     bool

	attempts atomic.Int64

	wake    chan struct{}
	stop    chan struct{}
	done    chan struct{}
	settled atomic.Bool
}

func (s *Store) AttachEmbedder(e embed.Embedder) { s.AttachEmbedderLog(e, nil) }

func (s *Store) AttachEmbedderLog(e embed.Embedder, log io.Writer) {
	if e == nil || s.vec.p.Load() != nil {
		return
	}
	read, err := sql.Open("sqlite", readOnlyDSN(s.path))
	if err != nil {
		read = s.db
	} else {
		read.SetMaxOpenConns(1)
	}
	v := &vectors{
		embedder: e, retry: vectorRetry, log: log, read: read,
		slot: map[string]int{}, roots: map[string][]passage{}, pending: map[string]string{},
		skipped: map[string]bool{}, dirty: map[string][]indexed{}, all: true,
		wake: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{}),
	}
	s.vec.p.Store(v)
	go v.run(s)
}

func (s *Store) NudgeVectors() {
	if v := s.vec.p.Load(); v != nil {
		v.poke()
	}
}

func (s *Store) nudgeVectors(root string, pieces []indexed) {
	v := s.vec.p.Load()
	if v == nil {
		return
	}
	v.dirtyMu.Lock()
	if root == "" {
		v.all = true
	} else {
		v.dirty[root] = pieces
	}
	v.settled.Store(false)
	v.dirtyMu.Unlock()
	v.poke()
}

func (s *Store) closeVectors() {
	if v := s.vec.p.Load(); v != nil {
		select {
		case <-v.stop:
		default:
			close(v.stop)
		}
		<-v.done
		if v.read != s.db {
			v.read.Close()
		}
	}
}

func (s *Store) HasVectors() bool { return s.vec.p.Load() != nil }

func (s *Store) Vectors() (VectorStatus, bool) {
	v := s.vec.p.Load()
	if v == nil {
		return VectorStatus{}, false
	}
	v.mu.RLock()
	defer v.mu.RUnlock()
	status := VectorStatus{Model: v.model, Pending: len(v.pending), Skipped: len(v.skipped),
		Err: v.lastErr, Settled: v.settled.Load()}
	for _, passages := range v.roots {
		for _, p := range passages {
			status.Passages++
			if _, ok := v.slot[p.hash]; ok {
				status.Embedded++
			}
		}
	}
	return status, true
}

func (s *Store) VectorAttempts() int {
	if v := s.vec.p.Load(); v != nil {
		return int(v.attempts.Load())
	}
	return 0
}

func (s *Store) WaitVectors(ctx context.Context) error {
	v := s.vec.p.Load()
	if v == nil {
		return ErrNoVectors
	}
	for !v.settled.Load() {
		select {
		case <-ctx.Done():
			v.mu.RLock()
			defer v.mu.RUnlock()
			if v.lastErr != "" {
				return errors.New(v.lastErr)
			}
			return ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	return nil
}

func (v *vectors) poke() {
	select {
	case v.wake <- struct{}{}:
	default:
	}
}

func (v *vectors) stopping() bool {
	select {
	case <-v.stop:
		return true
	default:
		return false
	}
}

type backoff struct {
	at   time.Time
	wait time.Duration
}

func (b *backoff) ready(now time.Time) bool { return !now.Before(b.at) }

func (b *backoff) failed(now time.Time, first time.Duration) {
	b.wait = min(max(b.wait*2, first), max(vectorRetryMost, first))
	b.at = now.Add(b.wait)
}

func (b *backoff) cleared() { *b = backoff{} }

func (v *vectors) run(s *Store) {
	defer close(v.done)
	var refreshing, draining backoff
	prepared := false
	for !v.stopping() {
		now := time.Now()
		var failure error
		if !prepared && refreshing.ready(now) {
			if err := v.prepare(s); err != nil {
				failure = err
				refreshing.failed(now, v.retry)
			} else {
				prepared = true
			}
		}
		if prepared && refreshing.ready(now) {
			roots, all := v.takeDirty()
			if err := v.refreshAll(s, roots, all); err != nil {
				v.putBack(roots, all)
				failure = err
				refreshing.failed(now, v.retry)
			} else {
				refreshing.cleared()
			}
		}
		if prepared && failure == nil && draining.ready(now) {
			if err := v.drain(s); err != nil {
				failure = err
				draining.failed(now, v.retry)
			} else {
				draining.cleared()
			}
		}
		v.report(failure)
		if v.stopping() {
			return
		}
		v.dirtyMu.Lock()
		if failure == nil && draining.ready(time.Now()) && v.idle() {
			v.settled.Store(true)
		}
		v.dirtyMu.Unlock()
		var timer <-chan time.Time
		if next := later(refreshing, draining); !next.IsZero() {
			timer = time.After(time.Until(next))
		}
		select {
		case <-v.stop:
			return
		case <-v.wake:
		case <-timer:
		}
	}
}

func later(backoffs ...backoff) time.Time {
	var next time.Time
	for _, b := range backoffs {
		if b.at.After(time.Now()) && (next.IsZero() || b.at.Before(next)) {
			next = b.at
		}
	}
	return next
}

func (v *vectors) report(failure error) {
	v.mu.Lock()
	was := v.lastErr
	if failure != nil {
		v.lastErr = failure.Error()
	} else if v.model != "" {
		v.lastErr = ""
	}
	now := v.lastErr
	v.mu.Unlock()
	if v.log == nil || was == now {
		return
	}
	if now != "" {
		fmt.Fprintf(v.log, "semantic index: stalled — %s\n", now)
	} else {
		fmt.Fprintln(v.log, "semantic index: embedding again")
	}
}

func (v *vectors) idle() bool {
	quiet := !v.all && len(v.dirty) == 0
	v.mu.RLock()
	defer v.mu.RUnlock()
	return quiet && len(v.pending) == 0 && v.model != ""
}

func (v *vectors) takeDirty() (map[string][]indexed, bool) {
	v.dirtyMu.Lock()
	defer v.dirtyMu.Unlock()
	roots, all := v.dirty, v.all
	v.dirty, v.all = map[string][]indexed{}, false
	return roots, all
}

func (v *vectors) putBack(roots map[string][]indexed, all bool) {
	v.dirtyMu.Lock()
	defer v.dirtyMu.Unlock()
	v.all = v.all || all
	for root, pieces := range roots {
		if _, newer := v.dirty[root]; !newer {
			v.dirty[root] = pieces
		}
	}
}

func (v *vectors) prepare(s *Store) error {
	model := v.embedder.Model()
	if model == "" {
		return errors.New("the embedder names no model")
	}
	if _, err := s.db.Exec("DELETE FROM record_vectors WHERE model <> ?", model); err != nil {
		return err
	}
	skipped, err := skippedHashes(v.read, model)
	if err != nil {
		return err
	}
	v.mu.Lock()
	v.model, v.skipped = model, skipped
	v.mu.Unlock()
	return nil
}

func skippedHashes(read dbtx, model string) (map[string]bool, error) {
	rows, err := read.Query(`SELECT payload FROM events WHERE type = ?`, EventVectorSkipped)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var payload string
		if err := rows.Scan(&payload); err != nil {
			return nil, err
		}
		var said struct {
			Hash  string `json:"hash"`
			Model string `json:"model"`
		}
		if json.Unmarshal([]byte(payload), &said) == nil && said.Model == model && said.Hash != "" {
			out[said.Hash] = true
		}
	}
	return out, rows.Err()
}

func (v *vectors) refreshAll(s *Store, roots map[string][]indexed, all bool) error {
	if all {
		pieces, err := s.writingPieces(v.read)
		if err != nil {
			return err
		}
		found, texts := s.passagesOf(pieces)
		if err := v.apply(s, found, texts, nil); err != nil {
			return err
		}
		if err := v.prune(s, texts); err != nil {
			return err
		}
	}
	for root, pieces := range roots {
		found, texts := s.passagesOf(pieces)
		if err := v.apply(s, found, texts, &root); err != nil {
			return err
		}
	}
	return nil
}

func (v *vectors) apply(s *Store, found map[string][]passage, texts map[string]string,
	root *string) error {
	v.mu.RLock()
	model := v.model
	missing := []string{}
	for hash := range texts {
		if _, ok := v.slot[hash]; !ok && !v.skipped[hash] {
			missing = append(missing, hash)
		}
	}
	v.mu.RUnlock()
	stored, err := storedVectors(v.read, model, missing)
	if err != nil {
		return err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	for hash, vec := range stored {
		v.put(hash, vec)
	}
	if root == nil {
		v.roots = found
		v.pending = map[string]string{}
	} else {
		delete(v.roots, *root)
		for key, passages := range found {
			v.roots[key] = passages
		}
	}
	for hash, text := range texts {
		if _, ok := v.slot[hash]; !ok && !v.skipped[hash] {
			v.pending[hash] = text
		}
	}
	if root != nil {
		v.prunePending()
	}
	return nil
}

func (v *vectors) prune(s *Store, texts map[string]string) error {
	v.mu.RLock()
	model := v.model
	v.mu.RUnlock()
	rows, err := v.read.Query(`SELECT hash FROM record_vectors WHERE model = ?`, model)
	if err != nil {
		return err
	}
	stale := []any{}
	for rows.Next() {
		var hash string
		if err := rows.Scan(&hash); err != nil {
			rows.Close()
			return err
		}
		if _, live := texts[hash]; !live {
			stale = append(stale, hash)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for start := 0; start < len(stale); start += 500 {
		chunk := stale[start:min(start+500, len(stale))]
		if _, err := s.db.Exec(`DELETE FROM record_vectors WHERE model = ? AND hash IN (`+
			placeholders(len(chunk))+`)`, append([]any{model}, chunk...)...); err != nil {
			return err
		}
	}
	return nil
}

func (v *vectors) prunePending() {
	live := map[string]bool{}
	for _, passages := range v.roots {
		for _, p := range passages {
			live[p.hash] = true
		}
	}
	for hash := range v.pending {
		if !live[hash] {
			delete(v.pending, hash)
		}
	}
}

func (v *vectors) put(hash string, vec []float32) {
	if _, ok := v.slot[hash]; ok {
		return
	}
	v.slot[hash] = len(v.flat)
	v.flat = append(v.flat, vec...)
}

func (v *vectors) drain(s *Store) error {
	for !v.stopping() {
		v.dirtyMu.Lock()
		dirty := v.all || len(v.dirty) > 0
		v.dirtyMu.Unlock()
		if dirty {
			v.poke()
			return nil
		}
		v.mu.RLock()
		model := v.model
		hashes := make([]string, 0, len(v.pending))
		for hash := range v.pending {
			hashes = append(hashes, hash)
		}
		sort.Strings(hashes)
		if len(hashes) > VectorBatch {
			hashes = hashes[:VectorBatch]
		}
		texts := make([]string, len(hashes))
		for i, hash := range hashes {
			texts[i] = v.pending[hash]
		}
		v.mu.RUnlock()
		if len(hashes) == 0 {
			return nil
		}
		vecs, err := v.embed(texts)
		if err == nil {
			if err := v.keep(s, model, hashes, vecs); err != nil {
				return err
			}
			continue
		}
		if v.stopping() {
			return nil
		}
		if len(hashes) == 1 && !embed.IsRefused(err) {
			return err
		}
		for i, hash := range hashes {
			one, err := v.embed(texts[i : i+1])
			switch {
			case err == nil:
				if err := v.keep(s, model, hashes[i:i+1], one); err != nil {
					return err
				}
			case v.stopping():
				return nil
			case embed.IsRefused(err):
				if err := v.skip(s, model, hash, err); err != nil {
					return err
				}
			default:
				return err
			}
		}
	}
	return nil
}

func (v *vectors) embed(texts []string) ([][]float32, error) {
	v.attempts.Add(1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-v.stop:
			cancel()
		case <-ctx.Done():
		}
	}()
	vecs, err := v.embedder.Embed(ctx, texts, embed.Document)
	if err == nil && len(vecs) != len(texts) {
		err = errors.New("the embedder answered a different number of vectors")
	}
	return vecs, err
}

func (v *vectors) keep(s *Store, model string, hashes []string, vecs [][]float32) error {
	if err := s.storeVectors(model, hashes, vecs); err != nil {
		return err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.model == model {
		for i, hash := range hashes {
			v.put(hash, vecs[i])
			delete(v.pending, hash)
		}
	}
	return nil
}

func (v *vectors) skip(s *Store, model, hash string, why error) error {
	v.mu.RLock()
	root := ""
	for key, passages := range v.roots {
		for _, p := range passages {
			if p.hash == hash {
				root = key
			}
		}
	}
	v.mu.RUnlock()
	if err := s.Append(EventVectorSkipped, EventIDs{}, map[string]any{
		"hash": hash, "model": model, "root": root, "why": why.Error(),
	}); err != nil {
		return err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.skipped[hash] = true
	delete(v.pending, hash)
	return nil
}

func (s *Store) storeVectors(model string, hashes []string, vecs [][]float32) error {
	at := now()
	return s.Tx(func(tx *Store) error {
		for i, hash := range hashes {
			if _, err := tx.q.Exec(
				`INSERT INTO record_vectors (hash, model, vec, at) VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING`,
				hash, model, vectorBlob(vecs[i]), at); err != nil {
				return err
			}
		}
		return nil
	})
}

func storedVectors(read dbtx, model string, hashes []string) (map[string][]float32, error) {
	out := map[string][]float32{}
	for start := 0; start < len(hashes); start += 500 {
		chunk := hashes[start:min(start+500, len(hashes))]
		args := []any{model}
		for _, hash := range chunk {
			args = append(args, hash)
		}
		rows, err := read.Query(`SELECT hash, vec FROM record_vectors WHERE model = ? AND hash IN (`+
			placeholders(len(chunk))+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var hash string
			var blob []byte
			if err := rows.Scan(&hash, &blob); err != nil {
				rows.Close()
				return nil, err
			}
			out[hash] = blobVector(blob)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func vectorBlob(vec []float32) []byte {
	out := make([]byte, 4*len(vec))
	for i, x := range vec {
		binary.LittleEndian.PutUint32(out[4*i:], math.Float32bits(x))
	}
	return out
}

func blobVector(blob []byte) []float32 {
	out := make([]float32, len(blob)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(blob[4*i:]))
	}
	return out
}

func VectorHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:16])
}

func embeddedText(piece indexed, body string) string {
	line := ""
	switch piece.Kind {
	case RecordFromOwner, RecordFromAgent:
		line = messageLine(piece.At, piece.Goal)
	default:
		line = strings.TrimSpace(piece.Title)
		if heading := strings.TrimSpace(piece.Heading); heading != "" {
			line += " — " + heading
		}
	}
	return embed.DocumentText(line, body)
}

func messageLine(at, goal string) string {
	day := at
	if len(day) > len("2006-01-02") {
		day = day[:len("2006-01-02")]
	}
	if goal = strings.TrimSpace(goal); goal != "" {
		return day + " — " + goal
	}
	return day
}

func rootOf(hit string) string {
	root, _, _ := strings.Cut(hit, "#")
	return root
}

func (s *Store) writingPieces(read dbtx) ([]indexed, error) {
	rows, err := read.Query(`SELECT hit, id, kind, task, at, title, heading, body
		FROM record_pieces ORDER BY seq`)
	if err != nil {
		return nil, err
	}
	at, pieces := map[string]int{}, []indexed{}
	for rows.Next() {
		var piece indexed
		var body string
		if err := rows.Scan(&piece.Hit, &piece.ID, &piece.Kind, &piece.TaskID, &piece.At,
			&piece.Title, &piece.Heading, &body); err != nil {
			rows.Close()
			return nil, err
		}
		i, seen := at[piece.Hit]
		if !seen {
			i = len(pieces)
			at[piece.Hit] = i
			pieces = append(pieces, indexed{Hit: piece.Hit, ID: piece.ID, Kind: piece.Kind,
				TaskID: piece.TaskID, At: piece.At})
		}
		if body == "" {
			pieces[i].Title, pieces[i].Heading = piece.Title, piece.Heading
			continue
		}
		pieces[i].Passages = append(pieces[i].Passages, body)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	raw, err := rawPages(read)
	if err != nil {
		return nil, err
	}
	goals, err := taskGoals(read, pieces)
	if err != nil {
		return nil, err
	}
	for i := range pieces {
		pieces[i].Raw = pieces[i].Kind == RecordDocument && raw[pieces[i].ID]
		pieces[i].Goal = goals[pieces[i].TaskID]
	}
	return pieces, nil
}

func taskGoals(read dbtx, pieces []indexed) (map[string]string, error) {
	ids, asked := []any{}, map[string]bool{}
	for _, piece := range pieces {
		if isMessage(piece.Kind) && piece.TaskID != "" && !asked[piece.TaskID] {
			asked[piece.TaskID] = true
			ids = append(ids, piece.TaskID)
		}
	}
	out := map[string]string{}
	for start := 0; start < len(ids); start += 500 {
		chunk := ids[start:min(start+500, len(ids))]
		rows, err := read.Query(`SELECT id, goal FROM tasks WHERE id IN (`+
			placeholders(len(chunk))+`)`, chunk...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id, goal string
			if err := rows.Scan(&id, &goal); err != nil {
				rows.Close()
				return nil, err
			}
			out[id] = goal
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func isMessage(kind string) bool { return kind == RecordFromOwner || kind == RecordFromAgent }

func (s *Store) passagesOf(pieces []indexed) (map[string][]passage, map[string]string) {
	found, texts := map[string][]passage{}, map[string]string{}
	for _, piece := range pieces {
		if piece.Raw {
			continue
		}
		n := 0
		for _, body := range piece.Passages {
			if strings.TrimSpace(body) == "" {
				continue
			}
			n++
			text := embeddedText(piece, body)
			hash := VectorHash(text)
			key := rootOf(piece.Hit)
			found[key] = append(found[key], passage{
				hit: piece.Hit, id: piece.ID, kind: piece.Kind, task: piece.TaskID, at: piece.At,
				n: n, hash: hash,
			})
			texts[hash] = text
		}
	}
	return found, texts
}

func rawPages(read dbtx) (map[string]bool, error) {
	rows, err := read.Query(`SELECT id FROM artifacts WHERE kind IN (?, ?)`, KindSource, KindEvidence)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// Locate ranks every embedded hit by its closest passage, closest first. A
// Limit of zero or less answers every hit.
func (s *Store) Locate(ctx context.Context, q LocateQuery) (LocateAnswer, error) {
	v := s.vec.p.Load()
	if v == nil {
		return LocateAnswer{}, ErrNoVectors
	}
	about := strings.TrimSpace(q.About)
	if about == "" {
		return LocateAnswer{}, errors.New("nothing to locate")
	}
	asked, err := v.embedder.Embed(ctx, []string{about}, embed.Query)
	if err != nil {
		return LocateAnswer{}, err
	}
	if len(asked) != 1 {
		return LocateAnswer{}, errors.New("the embedder answered no vector")
	}
	query := asked[0]
	type best struct {
		p     passage
		score float32
	}
	top := map[string]best{}
	pending := map[string]bool{}
	v.mu.RLock()
	for _, passages := range v.roots {
		for _, p := range passages {
			if q.Scope == LocateSubjects && !IsSubject(p.kind) {
				continue
			}
			at, ok := v.slot[p.hash]
			if ok && at+len(query) > len(v.flat) {
				continue
			}
			if !ok {
				pending[p.hash] = true
				continue
			}
			vec := v.flat[at : at+len(query)]
			var score float32
			for i, x := range query {
				score += x * vec[i]
			}
			if held, seen := top[p.hit]; !seen || score > held.score {
				top[p.hit] = best{p: p, score: score}
			}
		}
	}
	v.mu.RUnlock()
	ranked := make([]best, 0, len(top))
	for _, b := range top {
		ranked = append(ranked, b)
	}
	sort.Slice(ranked, func(i, j int) bool {
		a, b := ranked[i], ranked[j]
		if a.score != b.score {
			return a.score > b.score
		}
		if a.p.at != b.p.at {
			return a.p.at > b.p.at
		}
		return a.p.hit < b.p.hit
	})
	if q.Limit > 0 && len(ranked) > q.Limit {
		ranked = ranked[:q.Limit]
	}
	out := LocateAnswer{Pending: len(pending), Rows: make([]Located, 0, len(ranked))}
	for _, b := range ranked {
		id := b.p.id
		if isMessage(b.p.kind) {
			id = b.p.hit
		}
		out.Rows = append(out.Rows, Located{
			ID: id, Hit: b.p.hit, N: b.p.n, Kind: b.p.kind, TaskID: b.p.task, At: b.p.at,
			Score: b.score,
		})
	}
	return out, nil
}
