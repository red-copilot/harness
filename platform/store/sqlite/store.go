package sqlite

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	domain "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/platform/protocol"
	platformstore "github.com/red-copilot/harness/platform/store"
)

// Store is the single-transaction v6 command executor and projection reader.
// It owns all journal writes; no other method appends events or mutates graph
// projection tables.
type Store struct {
	database *Database
	clock    platformstore.Clock
	newID    func(string) string
	redactor *domain.Redactor
	goalRule platformstore.GoalRule
	packs    platformstore.PackResolver
	// intentPolicy enforces pack-declared actions and knowledge pins inside the
	// command transaction. Nil keeps embedding/testing behavior unchanged.
	intentPolicy platformstore.IntentPolicy

	// afterEvent is a test seam used to prove that a mid-command failure rolls
	// back both journal and projection writes. Production callers cannot set it.
	afterEvent func(domain.Event) error
}

// StoreOption configures a Store.
type StoreOption func(*Store) error

// WithClock supplies the server-authoritative clock.
func WithClock(clock platformstore.Clock) StoreOption {
	return func(store *Store) error {
		if clock == nil {
			return errors.New("store clock is nil")
		}
		store.clock = clock
		return nil
	}
}

// WithIDGenerator supplies deterministic IDs for tests and embedding.
func WithIDGenerator(generator func(string) string) StoreOption {
	return func(store *Store) error {
		if generator == nil {
			return errors.New("store id generator is nil")
		}
		store.newID = generator
		return nil
	}
}

// WithRedactor supplies the registered-secret redactor applied before any
// payload reaches the journal or projection.
func WithRedactor(redactor *domain.Redactor) StoreOption {
	return func(store *Store) error {
		if redactor == nil {
			return errors.New("store redactor is nil")
		}
		store.redactor = redactor
		return nil
	}
}

// WithGoalRule installs the pure graph predicate used by projects.complete.
func WithGoalRule(rule platformstore.GoalRule) StoreOption {
	return func(store *Store) error {
		if rule == nil {
			return errors.New("store goal rule is nil")
		}
		store.goalRule = rule
		return nil
	}
}

// WithPackResolver installs the static pack registry check used by
// projects.create before any event is appended.
// WithIntentPolicy installs the pack-derived direction policy. Production wiring
// passes the same registry used for pack resolution so pack rules are enforced by
// the single writer, not only by the dispatcher.
func WithIntentPolicy(policy platformstore.IntentPolicy) StoreOption {
	return func(store *Store) error {
		store.intentPolicy = policy
		return nil
	}
}

func WithPackResolver(resolver platformstore.PackResolver) StoreOption {
	return func(store *Store) error {
		if resolver == nil {
			return errors.New("store pack resolver is nil")
		}
		store.packs = resolver
		return nil
	}
}

// NewStore wraps an already initialized v6 schema.
func NewStore(database *Database, options ...StoreOption) (*Store, error) {
	if database == nil || database.db == nil {
		return nil, errors.New("v6 database is not open")
	}
	store := &Store{
		database: database,
		clock:    func() time.Time { return time.Now().UTC() },
		newID:    randomID,
		redactor: domain.NewRedactor(),
		goalRule: platformstore.DefaultGoalRule,
	}
	for _, option := range options {
		if option == nil {
			continue
		}
		if err := option(store); err != nil {
			return nil, err
		}
	}
	return store, nil
}

// Close closes the backing database.
func (s *Store) Close() error {
	if s == nil || s.database == nil {
		return nil
	}
	return s.database.Close()
}

// Execute performs one idempotent command in a single SQLite transaction.
func (s *Store) Execute(ctx context.Context, envelope protocol.CommandEnvelope) (protocol.WriteResult, error) {
	if s == nil || s.database == nil {
		return protocol.WriteResult{}, internalError("store is not open")
	}
	principal, ok := platformstore.PrincipalFromContext(ctx)
	if !ok {
		return protocol.WriteResult{}, forbiddenError("authenticated principal is required")
	}
	if err := principal.Validate(); err != nil {
		return protocol.WriteResult{}, forbiddenError(err.Error())
	}
	if !envelope.Type.Valid() {
		return protocol.WriteResult{}, invalidError(fmt.Sprintf("unknown command type %q", envelope.Type))
	}
	if strings.TrimSpace(envelope.CommandID) == "" {
		return protocol.WriteResult{}, invalidError("command_id is required")
	}
	// Authentication/role authorization precedes replay so an unauthorized
	// caller cannot use a guessed command id to retrieve another role's result.
	if !protocol.Allows(principal.Role, envelope.Type) {
		return protocol.WriteResult{}, forbiddenError(fmt.Sprintf("role %s cannot execute %s", principal.Role, envelope.Type))
	}

	tx, err := s.database.db.BeginTx(ctx, nil)
	if err != nil {
		return protocol.WriteResult{}, internalError("begin v6 command: " + err.Error())
	}
	defer func() { _ = tx.Rollback() }()

	scope := commandScope(envelope)
	if replay, found, err := readCommandReplay(ctx, tx, scope, envelope.CommandID); err != nil {
		return protocol.WriteResult{}, err
	} else if found {
		replay.Replayed = true
		return replay, nil
	}

	// Deduplication intentionally precedes body/state/revision validation.
	if err := envelope.Validate(); err != nil {
		return protocol.WriteResult{}, invalidError(err.Error())
	}
	body, err := envelope.DecodeBody()
	if err != nil {
		return protocol.WriteResult{}, invalidError(err.Error())
	}
	now := s.clock().UTC().Round(0)
	result, fingerprint, err := s.executeCommand(ctx, tx, envelope, body, principal, now)
	if err != nil {
		return protocol.WriteResult{}, err
	}
	result.Replayed = false
	if err := result.Validate(); err != nil {
		return protocol.WriteResult{}, internalError(err.Error())
	}
	if err := insertCommandLog(ctx, tx, scope, envelope, fingerprint, result, now); err != nil {
		return protocol.WriteResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return protocol.WriteResult{}, internalError("commit v6 command: " + err.Error())
	}
	return result, nil
}

func (s *Store) executeCommand(ctx context.Context, tx *sql.Tx, envelope protocol.CommandEnvelope, body any, principal platformstore.Principal, now time.Time) (protocol.WriteResult, string, error) {
	fingerprint, err := envelope.Fingerprint()
	if err != nil {
		return protocol.WriteResult{}, "", internalError("fingerprint command: " + err.Error())
	}
	switch envelope.Type {
	case protocol.CommandProjectCreate:
		result, err := s.createProject(ctx, tx, envelope, body.(*protocol.ProjectCreateRequest), principal, now)
		return result, fingerprint, err
	case protocol.CommandWorkerRegister:
		result, err := s.registerWorker(ctx, tx, envelope, body.(*protocol.WorkerRegisterRequest), principal, now)
		return result, fingerprint, err
	}

	projectID := envelope.ProjectID
	projection, events, err := s.loadReplay(ctx, tx, projectID)
	if err != nil {
		return protocol.WriteResult{}, "", err
	}
	if err := checkExpectedRevision(envelope.ExpectedRevision, projection.HeadSeq); err != nil {
		return protocol.WriteResult{}, "", err
	}

	exec := &execution{
		store: s, ctx: ctx, tx: tx, projectID: projectID,
		commandID: envelope.CommandID, actor: principal.Actor,
		projection: projection, eventCount: len(events),
	}
	// Lazy expiry is part of the same transaction as the requested mutation.
	switch envelope.Type {
	case protocol.CommandVerify, protocol.CommandExport, protocol.CommandSnapshot, protocol.CommandIntentReap:
	default:
		if _, err := exec.reapExpired(now, "lease expired"); err != nil {
			return protocol.WriteResult{}, "", err
		}
	}

	switch typed := body.(type) {
	case *protocol.ProjectActionRequest:
		if err := exec.projectAction(envelope.Type, typed, now); err != nil {
			return protocol.WriteResult{}, "", err
		}
	case *protocol.ProjectCompleteRequest:
		if err := exec.complete(typed, principal, now); err != nil {
			return protocol.WriteResult{}, "", err
		}
	case *protocol.ProjectReopenRequest:
		if err := exec.reopen(typed, principal, now); err != nil {
			return protocol.WriteResult{}, "", err
		}
	case *protocol.ProjectStagnateRequest:
		if err := exec.stagnate(typed, principal, now); err != nil {
			return protocol.WriteResult{}, "", err
		}
	case *protocol.FactCreateRequest:
		if err := exec.createFact(typed, principal, now); err != nil {
			return protocol.WriteResult{}, "", err
		}
	case *protocol.HintCreateRequest:
		if err := exec.createHint(typed, principal, now); err != nil {
			return protocol.WriteResult{}, "", err
		}
	case *protocol.IntentAbandonRequest:
		if err := exec.abandon(typed, now); err != nil {
			return protocol.WriteResult{}, "", err
		}
	case *protocol.IntentCreateRequest:
		if err := exec.createIntent(typed, principal, now); err != nil {
			return protocol.WriteResult{}, "", err
		}
	case *protocol.IntentProposeRequest:
		if err := exec.proposeIntent(typed, principal, now); err != nil {
			return protocol.WriteResult{}, "", err
		}
	case *protocol.IntentClaimRequest:
		if err := exec.claim(typed, now); err != nil {
			return protocol.WriteResult{}, "", err
		}
	case *protocol.IntentHeartbeatRequest:
		if err := exec.heartbeat(typed, now); err != nil {
			return protocol.WriteResult{}, "", err
		}
	case *protocol.IntentReleaseRequest:
		if err := exec.release(typed, principal, now); err != nil {
			return protocol.WriteResult{}, "", err
		}
	case *protocol.IntentConcludeRequest:
		if err := exec.conclude(typed, now); err != nil {
			return protocol.WriteResult{}, "", err
		}
	case *protocol.IntentReapRequest:
		if _, err := exec.reapExpired(now, typed.Reason); err != nil {
			return protocol.WriteResult{}, "", err
		}
	case *protocol.VerifyRequest:
		if err := s.verifyTx(ctx, tx, projectID); err != nil {
			return protocol.WriteResult{}, "", err
		}
	case *protocol.ExportRequest, *protocol.SnapshotRequest:
		// Export/snapshot are read projections. The command route validates and
		// records their idempotency; the HTTP read routes return the payload.
	default:
		return protocol.WriteResult{}, "", internalError(fmt.Sprintf("no executor for %T", body))
	}

	head := exec.projection.HeadSeq
	if head == 0 {
		return protocol.WriteResult{}, "", internalError("project has no committed head")
	}
	return protocol.WriteResult{ProjectID: projectID, EventSeq: head, Revision: head}, fingerprint, nil
}

func (s *Store) loadReplay(ctx context.Context, tx *sql.Tx, projectID string) (domain.Projection, []domain.Event, error) {
	events, err := eventsTx(ctx, tx, projectID, 0)
	if err != nil {
		return domain.Projection{}, nil, err
	}
	if len(events) == 0 {
		return domain.Projection{}, nil, notFoundError("project not found")
	}
	projection, err := domain.Replay(events)
	if err != nil {
		return domain.Projection{}, nil, chainError(err.Error())
	}
	return projection, events, nil
}

func commandScope(envelope protocol.CommandEnvelope) string {
	switch envelope.Type {
	case protocol.CommandProjectCreate, protocol.CommandWorkerRegister:
		return "server"
	default:
		return envelope.ProjectID
	}
}

func checkExpectedRevision(expected *uint64, current uint64) error {
	if expected != nil && *expected != current {
		return staleRevisionError(current)
	}
	return nil
}

func readCommandReplay(ctx context.Context, tx *sql.Tx, scope, commandID string) (protocol.WriteResult, bool, error) {
	var encoded []byte
	err := tx.QueryRowContext(ctx,
		`SELECT result_json FROM command_log WHERE scope_id = ? AND command_id = ?`, scope, commandID,
	).Scan(&encoded)
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.WriteResult{}, false, nil
	}
	if err != nil {
		return protocol.WriteResult{}, false, internalError("read command log: " + err.Error())
	}
	var result protocol.WriteResult
	if err := json.Unmarshal(encoded, &result); err != nil {
		return protocol.WriteResult{}, false, internalError("decode command result: " + err.Error())
	}
	if err := result.Validate(); err != nil {
		return protocol.WriteResult{}, false, internalError("invalid stored command result: " + err.Error())
	}
	result.Replayed = true
	return result, true, nil
}

func insertCommandLog(ctx context.Context, tx *sql.Tx, scope string, envelope protocol.CommandEnvelope, fingerprint string, result protocol.WriteResult, at time.Time) error {
	encoded, err := json.Marshal(protocol.WriteResult{
		ProjectID: result.ProjectID, EventSeq: result.EventSeq,
		Revision: result.Revision, Replayed: false,
	})
	if err != nil {
		return internalError("encode command result: " + err.Error())
	}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO command_log(scope_id, command_id, command_type, request_fingerprint, project_id, event_seq, revision, result_json, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		scope, envelope.CommandID, string(envelope.Type), fingerprint, result.ProjectID,
		int64(result.EventSeq), int64(result.Revision), encoded, formatTime(at),
	)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return conflictError("command id was concurrently recorded", result.Revision)
		}
		return internalError("write command log: " + err.Error())
	}
	return nil
}

// Projection reads the online projection. Verify separately checks that it is
// byte-for-byte replay-equivalent to the journal.
func (s *Store) Projection(ctx context.Context, projectID string) (domain.Projection, error) {
	if strings.TrimSpace(projectID) == "" {
		return domain.Projection{}, invalidError("project id is required")
	}
	// A projection spans several tables (project row, facts, intents, hints and
	// the event head). Reading them without a snapshot lets a concurrent reaper
	// or command commit between queries and makes revision/head disagree. Use a
	// read-only transaction so every query observes the same committed state.
	tx, err := s.database.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return domain.Projection{}, internalError("begin projection read: " + err.Error())
	}
	defer func() { _ = tx.Rollback() }()
	projection, err := s.loadOnlineProjection(ctx, tx, projectID)
	if err != nil {
		return domain.Projection{}, err
	}
	return projection, nil
}

// Events returns journal events after the supplied sequence in ascending order.
func (s *Store) Events(ctx context.Context, projectID string, after uint64) ([]domain.Event, error) {
	if strings.TrimSpace(projectID) == "" {
		return nil, invalidError("project id is required")
	}
	events, err := eventsQuery(ctx, s.database.db, projectID, after)
	if err != nil {
		return nil, err
	}
	return events, nil
}

// Event returns one journal event.
func (s *Store) Event(ctx context.Context, projectID string, seq uint64) (domain.Event, error) {
	if seq == 0 {
		return domain.Event{}, invalidError("event sequence must be positive")
	}
	events, err := eventsQuery(ctx, s.database.db, projectID, seq-1)
	if err != nil {
		return domain.Event{}, err
	}
	if len(events) == 0 || events[0].Seq != seq {
		return domain.Event{}, notFoundError("event not found")
	}
	return events[0], nil
}

// ListProjects returns projects ordered by creation time descending.
func (s *Store) ListProjects(ctx context.Context, limit int) ([]domain.Project, error) {
	if limit <= 0 {
		limit = 100
	}
	tx, err := s.database.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, internalError("begin project list read: " + err.Error())
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(ctx,
		`SELECT id FROM projects ORDER BY created_at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, internalError("list projects: " + err.Error())
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, internalError("scan project id: " + err.Error())
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, internalError("iterate projects: " + err.Error())
	}
	if err := rows.Close(); err != nil {
		return nil, internalError("close project rows: " + err.Error())
	}
	projects := make([]domain.Project, 0, len(ids))
	for _, id := range ids {
		projection, err := s.loadOnlineProjection(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		projects = append(projects, projection.Project)
	}
	return projects, nil
}

// Verify checks the event hash chain and online projection equivalence.
func (s *Store) Verify(ctx context.Context, projectID string) error {
	tx, err := s.database.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return internalError("begin verify read: " + err.Error())
	}
	defer func() { _ = tx.Rollback() }()
	return s.verifyTx(ctx, tx, projectID)
}

func (s *Store) verifyTx(ctx context.Context, db queryer, projectID string) error {
	events, err := eventsQuery(ctx, db, projectID, 0)
	if err != nil {
		return err
	}
	if len(events) == 0 {
		return notFoundError("project not found")
	}
	replayed, err := domain.Replay(events)
	if err != nil {
		return chainError(err.Error())
	}
	online, err := s.loadOnlineProjection(ctx, db, projectID)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(replayed, online) {
		replayedDigest, _ := replayed.Digest()
		onlineDigest, _ := online.Digest()
		return chainError(fmt.Sprintf("online projection %s does not match replay %s", onlineDigest, replayedDigest))
	}
	return nil
}

// Reap requeues all expired claims in one Project atomically.
func (s *Store) Reap(ctx context.Context, projectID, reason string) (int, error) {
	if strings.TrimSpace(reason) == "" {
		return 0, invalidError("reap reason is required")
	}
	tx, err := s.database.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, internalError("begin reap: " + err.Error())
	}
	defer func() { _ = tx.Rollback() }()
	projection, _, err := s.loadReplay(ctx, tx, projectID)
	if err != nil {
		return 0, err
	}
	exec := &execution{
		store: s, ctx: ctx, tx: tx, projectID: projectID,
		commandID: s.newID("reap"), actor: "reaper", projection: projection,
	}
	count, err := exec.reapExpired(s.clock().UTC().Round(0), reason)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, internalError("commit reap: " + err.Error())
	}
	return count, nil
}

// Recover invalidates claims left by a previous server process by requeuing
// them. Requeued claims retain their prior fence; the next claim advances it.
func (s *Store) Recover(ctx context.Context, reason string) (int, error) {
	if strings.TrimSpace(reason) == "" {
		return 0, invalidError("recovery reason is required")
	}
	projects, err := s.ListProjects(ctx, 1_000_000)
	if err != nil {
		return 0, err
	}
	total := 0
	for _, project := range projects {
		tx, err := s.database.db.BeginTx(ctx, nil)
		if err != nil {
			return total, internalError("begin recovery: " + err.Error())
		}
		projection, _, err := s.loadReplay(ctx, tx, project.ID)
		if err != nil {
			_ = tx.Rollback()
			return total, err
		}
		exec := &execution{
			store: s, ctx: ctx, tx: tx, projectID: project.ID,
			commandID: s.newID("recover"), actor: "recovery", projection: projection,
		}
		count, err := exec.requeueClaims(s.clock().UTC().Round(0), reason)
		if err != nil {
			_ = tx.Rollback()
			return total, err
		}
		if err := tx.Commit(); err != nil {
			return total, internalError("commit recovery: " + err.Error())
		}
		total += count
	}
	return total, nil
}

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

type execer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

var fallbackIDCounter atomic.Uint64

func randomID(prefix string) string {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err == nil {
		return prefix + "-" + hex.EncodeToString(raw[:])
	}
	// crypto/rand failure is exceptional, but ID generation must still return.
	// A per-process counter plus nanosecond time avoids a panic on the command
	// path while retaining practical uniqueness.
	data := fmt.Sprintf("%d-%d", fallbackIDCounter.Add(1), time.Now().UnixNano())
	sum := sha256.Sum256([]byte(data))
	return prefix + "-" + hex.EncodeToString(sum[:16])
}

func formatTime(value time.Time) string {
	return value.UTC().Round(0).Format(time.RFC3339Nano)
}

func parseTime(value string) (time.Time, error) {
	return time.Parse(time.RFC3339Nano, value)
}

func sortedIntentIDs(projection domain.Projection) []string {
	ids := projection.IntentIDs()
	sort.Strings(ids)
	return ids
}

func invalidError(message string) error {
	return protocol.Error{Code: protocol.ErrorInvalidArgument, Message: message}
}

func forbiddenError(message string) error {
	return protocol.Error{Code: protocol.ErrorForbidden, Message: message}
}

func notFoundError(message string) error {
	return protocol.Error{Code: protocol.ErrorNotFound, Message: message}
}

func conflictError(message string, revision uint64) error {
	return protocol.Error{Code: protocol.ErrorConflict, Message: message, CurrentRevision: revision}
}

func staleFenceError(revision uint64) error {
	return protocol.Error{Code: protocol.ErrorStaleFence, Message: "lease identity or fence does not match", CurrentRevision: revision}
}

func staleRevisionError(revision uint64) error {
	return protocol.Error{Code: protocol.ErrorStaleRevision, Message: "expected revision does not match current revision", CurrentRevision: revision}
}

func chainError(message string) error {
	return protocol.Error{Code: protocol.ErrorChainInvalid, Message: message}
}

func internalError(message string) error {
	return protocol.Error{Code: protocol.ErrorInternal, Message: "internal storage error"}
}
